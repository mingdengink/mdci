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
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

const usage = `用法: mdci [项目 ...] [-v|-w|--watch]
项目: kserver, kmanager, manager, server, client, website, aistudio, apk, msix
省略项目时根据当前仓库 origin 识别。按本地日期和远端标签计算版本，自动创建业务仓库标签。
Manager 需要干净且同步的本地 main，自动提交版本。APK 和 MSIX 共用 Manager 标签。
示例: mdci kserver kmanager -v（跟踪构建和部署）
补全: mdci completion powershell|bash|zsh|fish
认证: GH_TOKEN、GITHUB_TOKEN、gh auth login 或 Git 的 github.com 凭据。`

var tagID = regexp.MustCompile(`^[0-9a-f]{40}$`)
var origin = regexp.MustCompile(`(?i)^(?:https://(?:[^/@]+@)?github\.com(?::443)?/|git@github\.com:|ssh://git@github\.com(?::22)?/)mingdengink/(kaoyan_server|kaoyan_manager|tutor_manager|tutor_server|tutor_client|tutor_website|tutor_aistudio)(?:\.git)?/?$`)

type options struct {
	Project string `json:"project"`
	TagID   string `json:"tag_id"`
	Version string `json:"version"`
}

var projects = []string{"kserver", "kmanager", "manager", "server", "client", "website", "aistudio", "apk", "msix"}

func project(name string) bool {
	return slices.Contains(projects, name)
}

func parse(args []string, remote func() string) ([]options, bool, error) {
	var pos []string
	watch := false
	for _, arg := range args {
		if arg == "-v" || arg == "-w" || arg == "--watch" {
			watch = true
			continue
		}
		pos = append(pos, arg)
	}
	if len(pos) == 0 {
		m := origin.FindStringSubmatch(remote())
		if m == nil {
			return nil, false, errors.New("请指定项目或在业务仓库运行")
		}
		name := strings.ToLower(m[1])
		name = strings.Replace(name, "kaoyan_", "k", 1)
		name = strings.TrimPrefix(name, "tutor_")
		pos = []string{name}
	}
	var builds []options
	seen := map[string]bool{}
	for _, name := range pos {
		if !project(name) {
			return nil, false, fmt.Errorf("无效项目 %q，仅接受项目名，版本由 mdci 自动计算", name)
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
		builds = append(builds, options{Project: name})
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
	if !project(o.Project) || !tagID.MatchString(o.TagID) || !calendar.MatchString(o.Version) {
		return run, errors.New("缺少业务仓库标签，已停止发版")
	}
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
				if label == "kserver" || label == "kmanager" {
					var data struct {
						Jobs []struct{ Name, Conclusion string }
					}
					if err := a.request(ctx, "GET", path+"/jobs", nil, &data); err != nil {
						return err
					}
					if !slices.ContainsFunc(data.Jobs, func(j struct{ Name, Conclusion string }) bool { return j.Name == "deploy" && j.Conclusion == "success" }) {
						return errors.New("未确认部署完成，请核对 deploy 作业")
					}
					fmt.Printf("[%s] 构建与部署成功\n", label)
					return nil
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
		label := o.Project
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
	if len(args) > 0 {
		switch args[0] {
		case "__complete":
			for _, item := range completions(args[1:]) {
				fmt.Println(item)
			}
			return nil
		case "completion":
			if len(args) != 2 || shellScripts[args[1]] == "" {
				return errors.New("用法: mdci completion powershell|bash|zsh|fish")
			}
			fmt.Println(shellScripts[args[1]])
			return nil
		}
	}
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
	a := api{base: "https://api.github.com/repos/mingdengink/mdci/actions", token: token(ctx), client: &http.Client{Timeout: 30 * time.Second}}
	if a.token == "" {
		return errors.New("请设置 GH_TOKEN 或执行 gh auth login，需要 mdci 仓库 Actions 写权限")
	}
	repos := a
	repos.base = strings.TrimSuffix(a.base, "/mdci/actions")
	if err := repos.prepare(ctx, builds, time.Now()); err != nil {
		return err
	}
	return a.batch(ctx, builds, watch, 10*time.Second)
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := execute(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
