package look

import (
	"bufio"
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// What one render's browser may take of the machine, measured while it runs. A bare Chrome
// with a page open takes about 300 MB of memory (all its processes' proportional share,
// PSS) and 10 MB of profile: the rest is the page's.
var (
	maxMemory  int64 = 1536 << 20
	maxProfile int64 = 256 << 20
	watchEvery       = 200 * time.Millisecond
)

// watch measures the browser every watchEvery until ctx ends. Past a limit it kills the
// browser at once and cancels the render with ErrTooBig. The limits hold to within what a
// page can take in one interval.
func (b *browser) watch(ctx context.Context, cancel context.CancelCauseFunc) {
	t := time.NewTicker(watchEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if b.memory() > maxMemory || dirSize(b.profile) > maxProfile {
			cancel(ErrTooBig)
			b.kill()
			return
		}
	}
}

// kill ends Chrome and every process it started, without waiting: stop waits and cleans up.
func (b *browser) kill() {
	if b.cmd != nil && b.cmd.Process != nil {
		_ = syscall.Kill(-b.cmd.Process.Pid, syscall.SIGKILL)
	}
}

// waitGone waits, up to d, until no process is left in the group, which was sent SIGKILL:
// the browser's own process exits first, and a child holding much memory takes longer.
func waitGone(group int, d time.Duration) {
	end := time.Now().Add(d)
	for time.Now().Before(end) && inGroup(group) > 0 {
		time.Sleep(20 * time.Millisecond)
	}
}

// inGroup counts the processes in a process group.
func inGroup(group int) int {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		if pid, err := strconv.Atoi(e.Name()); err == nil && processGroup(pid) == group {
			n++
		}
	}
	return n
}

// memory is the proportional set size of every process in the browser's process group, in
// bytes: shared pages are counted once, in shares.
func (b *browser) memory() int64 {
	if b.cmd == nil || b.cmd.Process == nil {
		return 0
	}
	group := b.cmd.Process.Pid
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return 0
	}
	var total int64
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || processGroup(pid) != group {
			continue
		}
		total += pss(pid)
	}
	return total
}

// processGroup reads a process's group from /proc/<pid>/stat: the fifth field, counted
// after the name, which is in parentheses and may hold anything.
func processGroup(pid int) int {
	stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return -1
	}
	i := bytes.LastIndexByte(stat, ')')
	if i < 0 {
		return -1
	}
	fields := strings.Fields(string(stat[i+1:]))
	if len(fields) < 3 {
		return -1
	}
	group, err := strconv.Atoi(fields[2])
	if err != nil {
		return -1
	}
	return group
}

// pss is a process's proportional set size in bytes, from /proc/<pid>/smaps_rollup.
func pss(pid int) int64 {
	f, err := os.Open("/proc/" + strconv.Itoa(pid) + "/smaps_rollup")
	if err != nil {
		return 0
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if rest, ok := strings.CutPrefix(sc.Text(), "Pss:"); ok {
			kb, _ := strconv.ParseInt(strings.TrimSuffix(strings.TrimSpace(rest), " kB"), 10, 64)
			return kb << 10
		}
	}
	return 0
}

// dirSize is what the files under dir take, in bytes.
func dirSize(dir string) int64 {
	var total int64
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // a file that went while it was counted
		}
		if d.Type().IsRegular() {
			if info, err := d.Info(); err == nil {
				total += info.Size()
			}
		}
		return nil
	})
	return total
}

// sweep removes the profiles of renders that ended without cleaning up, such as when the
// hub was killed: any older than a render can last, so none still in use.
func sweep() {
	base := tempBase()
	entries, err := os.ReadDir(base)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), "hitokoma-look-") {
			continue
		}
		info, err := e.Info()
		if err != nil || time.Since(info.ModTime()) < 10*time.Minute {
			continue
		}
		if st, ok := info.Sys().(*syscall.Stat_t); !ok || int(st.Uid) != os.Getuid() {
			continue
		}
		_ = os.RemoveAll(filepath.Join(base, e.Name()))
	}
}
