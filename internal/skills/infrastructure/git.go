package infrastructure

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	d "portico/internal/skills/domain"
)

type Repository struct{}

var slugPair = regexp.MustCompile(`^[a-zA-Z0-9_-]+/[a-zA-Z0-9_.-]+$`)

func github(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	ssh := strings.HasPrefix(s, "git@github.com:") || strings.HasPrefix(s, "ssh://git@github.com/")
	for _, prefix := range []string{"https://github.com/", "git@github.com:", "ssh://git@github.com/"} {
		if strings.HasPrefix(s, prefix) {
			s = strings.TrimPrefix(s, prefix)
			break
		}
	}
	s = strings.TrimSuffix(strings.TrimSuffix(s, "/"), ".git")
	if !slugPair.MatchString(s) || strings.HasSuffix(s, "/.") || strings.HasSuffix(s, "/..") {
		return "", errors.New("invalid GitHub repository")
	}
	if ssh {
		return "git@github.com:" + s + ".git", nil
	}
	return "https://github.com/" + s + ".git", nil
}

func command(ctx context.Context, dir string, args ...string) *exec.Cmd {
	args = append([]string{"-c", "core.hooksPath=" + os.DevNull, "-c", "core.fsmonitor=false", "-c", "submodule.recurse=false", "-c", "protocol.ext.allow=never"}, args...)
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = append(cmd.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_SSH_COMMAND=ssh -o BatchMode=yes", "GCM_INTERACTIVE=never", "GIT_OPTIONAL_LOCKS=0")
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

func git(ctx context.Context, dir string, args ...string) (string, error) {
	out, err := command(ctx, dir, args...).Output()
	// 不把远端回显的认证信息带到界面或日志。
	if err != nil {
		return "", fmt.Errorf("git %s: %w", args[0], err)
	}
	return strings.TrimSpace(string(out)), nil
}

func localInfo(ctx context.Context, root string) (string, string, string, error) {
	branch, err := git(ctx, root, "symbolic-ref", "--short", "HEAD")
	if err != nil {
		return "", "", "", errors.New("repository has no active branch")
	}
	head, err := git(ctx, root, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return "", "", "", err
	}
	remote, _ := git(ctx, root, "remote", "get-url", "origin")
	remote, _ = github(remote)
	return head, branch, remote, nil
}

func clean(ctx context.Context, root string) error {
	status, err := git(ctx, root, "status", "--porcelain", "--untracked-files=normal")
	if err != nil {
		return err
	}
	if status != "" {
		return errors.New("dirty_worktree")
	}
	return nil
}

func (Repository) Inspect(ctx context.Context, in d.Input, update bool) (d.Snapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	var empty d.Snapshot
	src := d.Source{Kind: in.Kind, Location: strings.TrimSpace(in.Location), Branch: strings.TrimSpace(in.Branch), Subdir: strings.TrimSpace(in.Subdir), Daily: in.Daily}
	temp, err := os.MkdirTemp("", "portico-scan-*")
	if err != nil {
		return empty, err
	}
	defer os.RemoveAll(temp)
	root := src.Location
	var head string
	switch src.Kind {
	case "github":
		src.Location, err = github(root)
		if err != nil {
			return empty, err
		}
		src.Remote = src.Location
		args := []string{"clone", "--bare", "--depth=1", "--single-branch", "--no-tags"}
		if src.Branch != "" {
			if strings.HasPrefix(src.Branch, "-") {
				return empty, errors.New("invalid branch")
			}
			if _, err = git(ctx, temp, "check-ref-format", "refs/heads/"+src.Branch); err != nil {
				return empty, err
			}
			args = append(args, "--branch", src.Branch)
		}
		root = filepath.Join(temp, "repo")
		if _, err = git(ctx, temp, append(args, "--", src.Location, root)...); err != nil {
			return empty, err
		}
		src.Revision, src.Branch, _, err = localInfo(ctx, root)
		if err != nil {
			return empty, err
		}
	case "local", "clone":
		if !filepath.IsAbs(root) {
			return empty, errors.New("absolute directory required")
		}
		root, err = filepath.EvalSymlinks(root)
		if err != nil {
			return empty, err
		}
		src.Location = root
		if _, err = os.Lstat(filepath.Join(root, ".git")); err != nil {
			if !os.IsNotExist(err) || in.Kind == "clone" {
				return empty, err
			}
			src.Branch = ""
			return scan(root, src)
		}
		src.Kind = "clone"
		head, src.Branch, src.Remote, err = localInfo(ctx, root)
		if err != nil {
			return empty, err
		}
		if err = clean(ctx, root); err != nil {
			return empty, err
		}
		src.Revision = head
		if update {
			if in.Kind != "clone" {
				return empty, errors.New("branch_changed")
			}
			if src.Branch != in.Branch {
				return empty, errors.New("branch_changed")
			}
			remote, _ := git(ctx, root, "config", "--get", "branch."+src.Branch+".remote")
			if remote != "" && remote != "." {
				if strings.HasPrefix(remote, "-") {
					return empty, errors.New("invalid remote")
				}
				if _, err = git(ctx, root, "fetch", "--no-tags", "--no-write-fetch-head", "--no-recurse-submodules", "--", remote); err != nil {
					return empty, err
				}
				upstream, err := git(ctx, root, "rev-parse", "--verify", "@{upstream}")
				if err != nil {
					return empty, err
				}
				if upstream != head {
					if _, err = git(ctx, root, "merge-base", "--is-ancestor", head, upstream); err != nil {
						return empty, errors.New("diverged")
					}
					src.Revision = upstream
				}
			}
		}
	default:
		return empty, errors.New("invalid source type")
	}
	// 只读预览固定提交，不切换分支或执行仓库中的脚本。
	dest := filepath.Join(temp, "tree")
	if err = exportTree(ctx, root, src.Revision, dest); err != nil {
		return empty, err
	}
	out, err := scan(dest, src)
	out.Head = head
	return out, err
}

func exportTree(ctx context.Context, root, rev, dest string) error {
	cmd := command(ctx, root, "archive", "--format=tar", rev)
	stream, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err = cmd.Start(); err != nil {
		return err
	}
	defer stream.Close()
	tr := tar.NewReader(stream)
	var total, files int64
	extract := func() error {
		for {
			h, err := tr.Next()
			if err == io.EOF {
				_, err = io.Copy(io.Discard, stream)
				return err
			}
			if err != nil {
				return err
			}
			if h.Typeflag == tar.TypeDir || h.Typeflag == tar.TypeXGlobalHeader {
				continue
			}
			if h.Typeflag != tar.TypeReg || !filepath.IsLocal(h.Name) || strings.ContainsAny(h.Name, "\\:") {
				return fmt.Errorf("unsupported archive entry: %s", h.Name)
			}
			// 仓库可以包含未发布的文档和测试文件，实际技能仍受 32 MiB / 3000 文件限制。
			total += h.Size
			files++
			if h.Size < 0 || total > 128<<20 || files > 12000 {
				return errors.New("archive exceeds limits")
			}
			name := filepath.Join(dest, h.Name)
			if err = os.MkdirAll(filepath.Dir(name), 0700); err != nil {
				return err
			}
			data, err := io.ReadAll(tr)
			if err != nil {
				return err
			}
			if err = os.WriteFile(name, data, 0600|os.FileMode(h.Mode)&0100); err != nil {
				return err
			}
		}
	}
	if err = extract(); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return err
	}
	return cmd.Wait()
}

func (Repository) Advance(ctx context.Context, p d.Snapshot) error {
	src := p.Source
	if src.Kind != "clone" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	head, branch, remote, err := localInfo(ctx, src.Location)
	if err != nil {
		return err
	}
	if head != p.Head || branch != src.Branch || remote != src.Remote {
		return errors.New("branch_changed")
	}
	if err = clean(ctx, src.Location); err != nil {
		return err
	}
	if head == src.Revision {
		return nil
	}
	if _, err = git(ctx, src.Location, "merge-base", "--is-ancestor", head, src.Revision); err != nil {
		return errors.New("diverged")
	}
	_, err = git(ctx, src.Location, "merge", "--ff-only", "--no-autostash", "--no-overwrite-ignore", src.Revision)
	return err
}
