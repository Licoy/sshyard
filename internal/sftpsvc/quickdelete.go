package sftpsvc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"path"
	"strings"
	"time"

	"github.com/Licoy/sshyard/internal/session"
	"golang.org/x/crypto/ssh"
)

var (
	ErrQuickDeleteUnavailable = errors.New("quick delete unavailable")
	ErrQuickDeleteChanged     = errors.New("quick delete target changed")
	ErrQuickDeleteUnknown     = errors.New("quick delete result unknown")
)

// QuickDeletePaths 要求文件面板和远端 Shell 使用相同格式的绝对路径。
func QuickDeletePaths(dir, home string) bool {
	for _, p := range []string{dir, home} {
		if !path.IsAbs(p) || path.Clean(p) != p || windowsPath(p) || strings.ContainsRune(p, 0) {
			return false
		}
	}
	return true
}

// CheckQuickDelete 在拼接前验证所有原始条目，避免路径清理掩盖越级或空名称。
func CheckQuickDelete(dir, home string, entries []Entry) error {
	if !QuickDeletePaths(dir, home) {
		return ErrQuickDeleteUnavailable
	}
	if len(entries) == 0 {
		return ErrQuickDeleteChanged
	}
	seen := make(map[string]bool, len(entries))
	for _, e := range entries {
		if RemoteName(e.Name) != nil || seen[e.Name] {
			return ErrQuickDeleteChanged
		}
		seen[e.Name] = true
		p := path.Join(dir, e.Name)
		if RemoteWithin(p, home) || dir == "/" && (e.IsDir || e.Mode.IsDir()) && e.Mode&fs.ModeSymlink == 0 {
			return &fs.PathError{Op: "quick delete", Path: p, Err: ErrUnsafePath}
		}
	}
	return nil
}

// quickDeleteScript 整批预检通过后才删除。以当前目录为锚点，所有参数只含一个
// 文件名，避免把前导短横线解释为选项。脚本经标准输入传输，限制每次外部命令的参数量。
func quickDeleteScript(dir, home string, entries []Entry, progress bool) string {
	var b strings.Builder
	b.WriteString(`{
export LC_ALL=C
unset CDPATH
`)
	fmt.Fprintf(&b, "home=%s\ndir=%s\n", ShellQuote(home), ShellQuote(dir))
	b.WriteString(`cd -P . && [ "$PWD" = "$home" ] && [ -n "$HOME" ] &&
    cd -P "$HOME" && [ "$PWD" = "$home" ] &&
    cd -P "$dir" && [ "$PWD" = "$dir" ] || exit 81
`)
	if progress {
		b.WriteString(`case "$(find --version 2>/dev/null)" in *"GNU findutils"*) ;; *) exit 82 ;; esac
`)
	} else {
		b.WriteString("command -v rm >/dev/null || exit 82\n")
	}
	// 不用列表中的 IsDir 判断链接类型，目录链接在文件面板里也能打开。
	var files, dirs []string
	for _, e := range entries {
		q := ShellQuote("./" + e.Name)
		switch {
		case e.Mode&fs.ModeSymlink != 0:
			fmt.Fprintf(&b, "[ -L %s ] || exit 81\n", q)
			files = append(files, q)
		case e.IsDir || e.Mode.IsDir():
			fmt.Fprintf(&b, "[ ! -L %s ] && [ -d %s ] || exit 81\n", q, q)
			dirs = append(dirs, q)
		default:
			fmt.Fprintf(&b, "[ ! -L %s ] && [ -e %s ] && [ ! -d %s ] || exit 81\n", q, q, q)
			files = append(files, q)
		}
	}
	var count, remove strings.Builder
	for i, args := range [][]string{files, dirs} {
		for len(args) > 0 {
			n, size := 1, len(args[0])
			for n < len(args) && size+len(args[n])+16 < 32<<10 {
				size += len(args[n]) + 16
				n++
			}
			batch := strings.Join(args[:n], " ")
			args = args[n:]
			if progress {
				find := "find -P " + batch + " -depth"
				if i == 0 {
					find += " -maxdepth 0"
				}
				fmt.Fprintf(&count, "%s -printf . || exit 83\n", find)
				fmt.Fprintf(&remove, "%s -delete -printf '.\\c' || exit 84\n", find)
			} else {
				rm := "rm"
				if i == 1 {
					rm += " -r"
				}
				fmt.Fprintf(&remove, "%s %s </dev/null || exit 84\n", rm, batch)
			}
		}
	}
	b.WriteString("printf B\n")
	b.WriteString(count.String())
	b.WriteString("printf D\n")
	b.WriteString(remove.String())
	b.WriteString("printf E\n}\n")
	return b.String()
}

// B 到 D 之间的点是统计数量，D 到 E 之间只计删除成功的条目。
// 不能按文件名或换行计数，也不能假设 SSH 的一次写入就是一条消息。
type deleteCounter struct {
	phase       byte
	total, done int64
	report      func(int64, int64)
	next        time.Time
	invalid     bool
}

func (p *deleteCounter) Write(data []byte) (int, error) {
	for _, v := range data {
		switch {
		case v == 'B' && p.phase == 0:
			p.phase = v
		case v == 'D' && p.phase == 'B':
			p.phase = v
		case v == 'E' && p.phase == 'D':
			p.phase = v
		case v == '.' && p.phase == 'B' && p.report != nil:
			p.total++
		case v == '.' && p.phase == 'D' && p.report != nil:
			p.done++
		default:
			p.invalid = true
		}
	}
	if p.report != nil && p.phase == 'D' && !p.invalid && p.total > 0 && p.done <= p.total && !time.Now().Before(p.next) {
		p.next = time.Now().Add(100 * time.Millisecond)
		p.report(p.done, p.total)
	}
	return len(data), nil
}

// 远程命令可能为每个失败项输出一行，限制内存占用并继续排空 SSH 通道。
type deleteErrors struct{ b bytes.Buffer }

func (e *deleteErrors) Write(data []byte) (int, error) {
	if left := 4096 - e.b.Len(); left > 0 {
		e.b.Write(data[:min(left, len(data))])
	}
	return len(data), nil
}

// QuickDelete 只在列出这些文件的原 SSH 连接上运行一次。report 为空时跳过统计。
func (c *Client) QuickDelete(ctx context.Context, dir, home string, entries []Entry, report func(done, total int64)) error {
	if c.conn == nil || c.sudo != nil || c.container != nil {
		return ErrQuickDeleteUnavailable
	}
	if err := CheckQuickDelete(dir, home, entries); err != nil {
		return err
	}
	script := quickDeleteScript(dir, home, entries, report != nil)
	counter := deleteCounter{report: report}
	var stderr deleteErrors
	started := false
	log.Printf("INFO 快速删除远程调用 入参 项目数=%d 统计=%t", len(entries), report != nil)
	err := session.ExecScriptStarted(ctx, c.conn, script, &counter, &stderr, func(*ssh.Session) { started = true })
	log.Printf("INFO 快速删除远程响应 已启动=%t 阶段=%q 已删计数=%d 总计数=%d 错误类型=%T", started, counter.phase, counter.done, counter.total, err)
	if err != nil {
		if !started {
			return ErrQuickDeleteUnavailable
		}
		var exit *ssh.ExitError
		if !errors.As(err, &exit) || exit.ExitStatus() < 0 {
			return ErrQuickDeleteUnknown
		}
		switch exit.ExitStatus() {
		case 81:
			return ErrQuickDeleteChanged
		case 82, 126, 127:
			return ErrQuickDeleteUnavailable
		}
		if reason := strings.TrimSpace(stderr.b.String()); reason != "" {
			return errors.New(reason)
		}
		return err
	}
	if counter.invalid || counter.phase != 'E' {
		return ErrQuickDeleteUnknown
	}
	if report != nil {
		if counter.total == 0 || counter.total != counter.done {
			return ErrQuickDeleteChanged
		}
		report(counter.done, counter.total)
	}
	return nil
}
