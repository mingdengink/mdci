package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"regexp"
	"strings"
	"sync"
	"time"
)

const usage = `用法: release [项目[-版本] ...] [-w|--watch]
项目: manager, server, client, website, aistudio, apk, msix, all
省略项目时读取当前 Git 仓库的 mingdengink origin。省略版本按设备本地日期自动打标发版。
自动模式使用远端 main，Manager 需要本地干净且同步的 main，自动提交版本。
manager 并行构建 Web、APK、MSIX。all 只支持 main。
示例:
  release server-v1.2.2 manager-v1.4.30 -w
  release server manager -w
  release manager-main
  release v1.4.30 --watch
  release all
新标签会触发业务仓库 CI，manager 正式版还会更新安装包配置。Ctrl+C 只停止等待。
认证: GH_TOKEN、GITHUB_TOKEN、gh auth login 或 Git 的 github.com 凭据。`

var (
	version = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+$`)
	origin  = regexp.MustCompile(`(?i)^(?:https://(?:[^/@]+@)?github\.com(?::443)?/|git@github\.com:|ssh://git@github\.com(?::22)?/)mingdengink/(manager|server|client|website|aistudio)(?:\.git)?/?$`)
)

type options struct {
	Project string `json:"project"`
	Source  string `json:"source"`
}

func project(name string) bool {
	switch name {
	case "manager", "server", "client", "website", "aistudio", "apk", "msix", "all":
		return true
	}
	return false
}

func parse(args []string, remote func() string) ([]options, bool, error) {
	var pos []string
	watch := false
	for _, arg := range args {
		if arg == "-w" || arg == "--watch" {
			watch = true
			continue
		}
		pos = append(pos, arg)
	}
	if len(pos) == 0 {
		pos = []string{""}
	}
	var builds []options
	seen := map[string]bool{}
	for len(pos) > 0 {
		arg := pos[0]
		pos = pos[1:]
		name, source, combined := strings.Cut(arg, "-")
		if !combined {
			if name == "all" {
				source = "main"
			}
			if arg == "" || arg == "main" || version.MatchString(arg) {
				if len(builds) != 0 || len(pos) != 0 {
					return nil, false, errors.New("请使用 项目-vX.Y.Z 格式，如 release server-v1.2.2")
				}
				m := origin.FindStringSubmatch(remote())
				if m == nil {
					return nil, false, errors.New("无法从 origin 识别 mingdengink 业务仓库，请指定项目，如 release server")
				}
				name, source = strings.ToLower(m[1]), arg
			}
		}
		if !project(name) || (combined || source != "") && source != "main" && !version.MatchString(source) {
			return nil, false, fmt.Errorf("无效参数 %q，请运行 release --help", arg)
		}
		if name == "all" && (source != "main" || len(builds) > 0 || len(pos) > 0) {
			return nil, false, errors.New("all 只能单独构建 main")
		}
		targets := []string{name}
		if name == "manager" {
			targets = append(targets, "apk", "msix")
		}
		for _, target := range targets {
			if seen[target] {
				return nil, false, fmt.Errorf("构建目标重复: %s", target)
			}
			seen[target] = true
		}
		builds = append(builds, options{name, source})
	}
	return builds, watch, nil
}

func token(ctx context.Context) string {
	for _, name := range []string{"GH_TOKEN", "GITHUB_TOKEN"} {
		if t := strings.TrimSpace(os.Getenv(name)); t != "" {
			return t
		}
	}
	if b, err := exec.CommandContext(ctx, "gh", "auth", "token", "--hostname", "github.com").Output(); err == nil && len(bytes.TrimSpace(b)) > 0 {
		return strings.TrimSpace(string(b))
	}
	cmd := exec.CommandContext(ctx, "git", "credential", "fill")
	cmd.Dir, _ = os.UserHomeDir()
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GCM_INTERACTIVE=never")
	cmd.Stdin = strings.NewReader("protocol=https\nhost=github.com\n\n")
	if b, err := cmd.Output(); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			if t, ok := strings.CutPrefix(line, "password="); ok {
				return strings.TrimSpace(t)
			}
		}
	}
	return ""
}

type api struct {
	base, token string
	client      *http.Client
}

func (a api) request(ctx context.Context, method, path string, body io.Reader, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, a.base+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+a.token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2026-03-10")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var failure struct{ Message string }
		_ = json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&failure)
		return fmt.Errorf("GitHub %s: %s", resp.Status, failure.Message)
	}
	if resp.StatusCode == http.StatusNoContent {
		return errors.New("GitHub 已接受构建，但未返回运行 ID，请查看 Actions，勿重复提交")
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

type runInfo struct {
	ID  int64  `json:"workflow_run_id"`
	URL string `json:"html_url"`
}

func (a api) dispatch(ctx context.Context, o options) (runInfo, error) {
	var run runInfo
	body, err := json.Marshal(map[string]any{"ref": "main", "inputs": o})
	if err != nil {
		return run, err
	}
	err = a.request(ctx, "POST", "/workflows/build.yml/dispatches", bytes.NewReader(body), &run)
	if err == nil && run.ID <= 0 {
		err = errors.New("未获得运行 ID，请在 Actions 确认提交结果")
	}
	return run, err
}

func (a api) watch(ctx context.Context, id int64, interval time.Duration, label string) error {
	path := fmt.Sprintf("/runs/%d", id)
	last := ""
	failures := 0
	for {
		var run struct{ Status, Conclusion string }
		err := a.request(ctx, "GET", path, nil, &run)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			failures++
			if failures >= 4 {
				return fmt.Errorf("查询进度失败，请通过上方链接查看: %w", err)
			}
		} else {
			failures = 0
			if run.Status == "completed" {
				if run.Conclusion != "success" {
					return fmt.Errorf("构建结束: %s", run.Conclusion)
				}
				fmt.Printf("[%s] 构建成功\n", label)
				return nil
			}
			progress := run.Status
			if run.Status == "in_progress" {
				var data struct {
					Jobs []struct{ Name, Status, Conclusion string }
				}
				if a.request(ctx, "GET", path+"/jobs", nil, &data) == nil {
					for _, j := range data.Jobs {
						status := j.Status
						if j.Conclusion != "" {
							status = j.Conclusion
						}
						progress += fmt.Sprintf(" | %s: %s", j.Name, status)
					}
				}
			}
			if progress != last {
				fmt.Printf("[%s] %s\n", label, progress)
				last = progress
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(interval):
		}
	}
}

func (a api) batch(ctx context.Context, builds []options, watch bool, interval time.Duration) error {
	var wg sync.WaitGroup
	results := make(chan error, len(builds))
	for _, o := range builds {
		if ctx.Err() != nil {
			break
		}
		label := o.Project + "-" + o.Source
		r, err := a.dispatch(ctx, o)
		if err != nil {
			fmt.Fprintf(os.Stderr, "[%s] 提交失败: %v\n", label, err)
			results <- fmt.Errorf("%s 提交未确认", label)
			continue
		}
		fmt.Printf("[%s] %s\n", label, r.URL)
		if watch {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if err := a.watch(ctx, r.ID, interval, label); err != nil {
					results <- fmt.Errorf("%s: %w", label, err)
				}
			}()
		}
	}
	wg.Wait()
	close(results)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var errs []error
	for err := range results {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

func execute(ctx context.Context, args []string) error {
	for _, arg := range args {
		if arg == "--help" || arg == "-h" {
			fmt.Println(usage)
			return nil
		}
	}
	builds, watch, err := parse(args, func() string {
		b, _ := exec.CommandContext(ctx, "git", "remote", "get-url", "origin").Output()
		return strings.TrimSpace(string(b))
	})
	if err != nil {
		return err
	}
	a := api{base: "https://api.github.com/repos/mingdengink/release/actions", token: token(ctx), client: &http.Client{Timeout: 30 * time.Second}}
	if a.token == "" {
		return errors.New("请设置 GH_TOKEN 或执行 gh auth login，需要 release 仓库 Actions 写权限")
	}
	repos := a
	repos.base = strings.TrimSuffix(a.base, "/release/actions")
	if err := repos.prepare(ctx, builds, time.Now()); err != nil {
		return err
	}
	return a.batch(ctx, builds, watch, 10*time.Second)
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := execute(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
