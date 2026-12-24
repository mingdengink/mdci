package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var calendar = regexp.MustCompile(`^v(20[0-9]{2})\.([1-9][0-9]{2,3})\.([1-9][0-9]*)$`)

func nextVersion(now time.Time, tags []string) (string, error) {
	y, m, d := now.Date()
	if y < 2000 || y > 2099 {
		return "", errors.New("设备年份超出 2000–2099")
	}
	day := y*10000 + int(m)*100 + d
	seq := 0
	for _, tag := range tags {
		parts := calendar.FindStringSubmatch(tag)
		if parts == nil {
			continue
		}
		year, _ := strconv.Atoi(parts[1])
		md, _ := strconv.Atoi(parts[2])
		date := time.Date(year, time.Month(md/100), md%100, 0, 0, 0, 0, time.UTC)
		if int(date.Month()) != md/100 || date.Day() != md%100 {
			continue
		}
		prev := year*10000 + md
		if prev > day {
			return "", fmt.Errorf("远端已有更晚日期的标签 %s，请检查本地日期和时区", tag)
		}
		if prev == day {
			n, err := strconv.Atoi(parts[3])
			if err != nil || n >= 99 {
				return "", errors.New("今天已达到 99 个发布版本")
			}
			seq = max(seq, n)
		}
	}
	return fmt.Sprintf("v%d.%d%02d.%d", y, m, d, seq+1), nil
}

type plan struct{ repo, tag, sha string }

func (a api) planVersion(ctx context.Context, repo string, now time.Time) (plan, error) {
	var tags []string
	for page := 1; ; page++ {
		var list []struct{ Name string }
		path := fmt.Sprintf("/%s/tags?per_page=100&page=%d", repo, page)
		if err := a.request(ctx, "GET", path, nil, &list); err != nil {
			return plan{}, err
		}
		for _, v := range list {
			tags = append(tags, v.Name)
		}
		if len(list) < 100 {
			break
		}
	}
	tag, err := nextVersion(now, tags)
	if err != nil {
		return plan{}, err
	}
	var head struct{ Object struct{ SHA string } }
	if err = a.request(ctx, "GET", "/"+repo+"/git/ref/heads/main", nil, &head); err != nil {
		return plan{}, err
	}
	if head.Object.SHA == "" {
		return plan{}, errors.New("无法确定远端 main 提交")
	}
	return plan{repo, tag, head.Object.SHA}, nil
}

func (b options) repo() string {
	if b.Project == "apk" || b.Project == "msix" {
		return "tutor_manager"
	}
	if b.Project == "kserver" || b.Project == "kmanager" {
		return "kaoyan_" + b.Project[1:]
	}
	return "tutor_" + b.Project
}

// Resolve all projects first. The version labels the run. The tag object ID pins the source.
func (a api) prepare(ctx context.Context, builds []options, now time.Time) error {
	plans := map[string]plan{}
	var order []string
	for _, b := range builds {
		if !project(b.Project) || b.TagID != "" || b.Version != "" {
			return errors.New("只允许自动创建标签")
		}
		repo := b.repo()
		if _, ok := plans[repo]; ok {
			continue
		}
		p, err := a.planVersion(ctx, repo, now)
		if err != nil {
			return fmt.Errorf("%s: %w", repo, err)
		}
		plans[repo] = p
		if repo != "tutor_manager" {
			order = append(order, repo)
		}
	}
	ids := map[string]string{}
	if p, ok := plans["tutor_manager"]; ok {
		root, err := managerRoot(ctx)
		if err != nil {
			return err
		}
		if err = publishManager(ctx, root, p); err != nil {
			return fmt.Errorf("manager-%s: %w", p.tag, err)
		}
		id, err := git(ctx, root, "rev-parse", "refs/tags/"+p.tag)
		if err != nil || !tagID.MatchString(id) {
			return errors.New("无法确认 Manager 标签对象")
		}
		ids["tutor_manager"] = id
	}
	for _, repo := range order {
		p := plans[repo]
		data, _ := json.Marshal(map[string]string{"tag": p.tag, "message": "mdci " + p.tag, "object": p.sha, "type": "commit"})
		var obj struct{ SHA string }
		if err := a.request(ctx, "POST", "/"+repo+"/git/tags", bytes.NewReader(data), &obj); err != nil {
			return fmt.Errorf("%s 创建标签对象失败: %w", repo, err)
		}
		if !tagID.MatchString(obj.SHA) {
			return errors.New("无效标签对象")
		}
		body, _ := json.Marshal(map[string]string{"ref": "refs/tags/" + p.tag, "sha": obj.SHA})
		var created struct {
			Ref    string
			Object struct{ SHA string }
		}
		if err := a.request(ctx, "POST", "/"+repo+"/git/refs", bytes.NewReader(body), &created); err != nil {
			return fmt.Errorf("%s-%s 创建标签失败，请核对远端: %w", repo, p.tag, err)
		}
		if created.Ref != "refs/tags/"+p.tag || created.Object.SHA != obj.SHA {
			return fmt.Errorf("%s 标签返回异常", repo)
		}
		ids[repo] = obj.SHA
		fmt.Printf("已创建 %s-%s (%s)\n", repo, p.tag, p.sha)
	}
	for i, b := range builds {
		builds[i].TagID = ids[b.repo()]
		builds[i].Version = plans[b.repo()].tag
	}
	return nil
}

func git(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w", args[0], err)
	}
	return strings.TrimSpace(string(out)), nil
}

func managerRoot(ctx context.Context) (string, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	root, err := git(ctx, cwd, "rev-parse", "--show-toplevel")
	if err != nil {
		root = cwd
	}
	for _, dir := range []string{
		root,
		filepath.Join(root, "manager"),
		filepath.Join(root, "tutor_manager"),
		filepath.Join(filepath.Dir(root), "manager"),
		filepath.Join(filepath.Dir(root), "tutor_manager"),
	} {
		url, err := git(ctx, dir, "remote", "get-url", "--push", "origin")
		match := origin.FindStringSubmatch(url)
		if err == nil && match != nil && strings.EqualFold(match[1], "tutor_manager") {
			return dir, nil
		}
	}
	return "", errors.New("请在本地 Manager 仓库或其相邻业务仓库运行自动发版")
}

var pubVersion = regexp.MustCompile(`(?m)^version:[ \t]+([0-9]+\.[0-9]+\.[0-9]+)(?:\+[0-9]+)?[ \t]*\r?$`)

func publishManager(ctx context.Context, root string, p plan) error {
	sha, err := updateManager(ctx, root, p)
	if err != nil {
		return err
	}
	ref := "refs/tags/" + p.tag
	local, err := git(ctx, root, "tag", "--list", p.tag)
	if err != nil {
		return err
	}
	if local == "" {
		if _, err = git(ctx, root, "tag", "-a", "-m", "mdci "+p.tag, p.tag, sha); err != nil {
			return err
		}
	} else if target, e := git(ctx, root, "rev-parse", ref+"^{tag}^{commit}"); e != nil || target != sha {
		return errors.New("同名本地标签指向其他提交，已停止")
	}
	out, err := git(ctx, root, "push", "--porcelain", "origin", ref)
	if err != nil || !strings.Contains(out, "*\t") {
		return errors.New("标签未确认新建，请核对远端标签")
	}
	fmt.Printf("已创建 manager-%s (%s)\n", p.tag, sha)
	return nil
}

func updateManager(ctx context.Context, root string, p plan) (string, error) {
	run := func(args ...string) (string, error) { return git(ctx, root, args...) }
	branch, err := run("branch", "--show-current")
	if err != nil || branch != "main" {
		return "", errors.New("Manager 需切换到 main")
	}
	head, err := run("rev-parse", "HEAD")
	if err != nil || head != p.sha {
		return "", errors.New("请先将 Manager 本地 main 和远端同步")
	}
	status, err := run("status", "--porcelain")
	if err != nil || status != "" {
		return "", errors.New("Manager 有未提交改动，请先处理后再发版")
	}
	path := filepath.Join(root, "pubspec.yaml")
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	positions := pubVersion.FindAllSubmatchIndex(raw, -1)
	if len(positions) != 1 {
		return "", errors.New("无法识别 Manager pubspec.yaml 版本")
	}
	idx := positions[0]
	updated := string(raw[:idx[2]]) + strings.TrimPrefix(p.tag, "v") + string(raw[idx[3]:])
	if updated == string(raw) {
		return head, nil
	}
	dart, err := exec.LookPath("dart")
	if err != nil {
		return "", fmt.Errorf("无法在 PATH 中找到 Dart，请先安装 Dart 或 Flutter SDK: %w", err)
	}
	dart, err = filepath.Abs(dart)
	if err != nil {
		return "", err
	}
	cmd := dartFormat(ctx, dart)
	if cmd.Err != nil {
		return "", cmd.Err
	}
	if err = os.WriteFile(path, []byte(updated), 0644); err != nil {
		return "", err
	}
	cmd.Dir = root
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err = cmd.Run(); err != nil {
		return "", fmt.Errorf("Manager 格式化失败: %w", err)
	}
	if changes, err := run("status", "--porcelain"); err != nil || changes != "M pubspec.yaml" {
		return "", errors.New("格式化后发现额外改动，请检查 Manager 工作区再提交")
	}
	if _, err = run("add", "--", "pubspec.yaml"); err != nil {
		return "", err
	}
	if _, err = run("commit", "-m", "chore: release "+p.tag, "--", "pubspec.yaml"); err != nil {
		return "", err
	}
	sha, err := run("rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	if _, err = run("push", "origin", "HEAD:refs/heads/main"); err != nil {
		return "", fmt.Errorf("请检查 Manager 本地版本提交，未打标签: %w", err)
	}
	return sha, nil
}
