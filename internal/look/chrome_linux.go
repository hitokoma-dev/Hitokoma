package look

import (
	"context"
	"io"
	"net"
	"os"
	"os/exec"
	"sync/atomic"
	"syscall"
	"time"
)

// browser is one Chrome, started for one render.
type browser struct {
	cmd     *exec.Cmd
	in      io.WriteCloser // commands, to Chrome's fd 3
	out     io.ReadCloser  // answers and events, from Chrome's fd 4
	profile string
	proxy   net.Listener
	tries   atomic.Int32 // connections the browser made to the proxy, which refused each
}

// chromeArgs start Chrome headless and off the network. Two of its settings each keep it
// off by themselves, and network_test.go shows each holding alone: every name and address
// resolves to nothing, so no connection can start, the proxy's own included; and all its
// traffic goes to proxy, a listener the hub holds that refuses every connection,
// loopback's too (<-loopback takes it off the list of what bypasses a proxy). WebRTC's
// UDP, which neither covers, may only go by the proxy. The rest keeps Chrome from calling
// home.
func chromeArgs(profile, proxy string) []string {
	return []string{
		"--headless=new",
		"--remote-debugging-pipe",
		"--user-data-dir=" + profile,
		"--proxy-server=http://" + proxy,
		"--proxy-bypass-list=<-loopback>",
		"--host-resolver-rules=MAP * ~NOTFOUND",
		"--webrtc-ip-handling-policy=disable_non_proxied_udp",
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-background-networking",
		"--disable-component-update",
		"--disable-default-apps",
		"--disable-extensions",
		"--disable-component-extensions-with-background-pages",
		"--disable-sync",
		"--disable-domain-reliability",
		"--disable-client-side-phishing-detection",
		"--disable-breakpad",
		"--no-pings",
		"--password-store=basic",
		"--disable-features=Translate,MediaRouter,OptimizationHints,AutofillServerCommunication",
		"--mute-audio",
		"--hide-scrollbars",
		"about:blank",
	}
}

// start starts Chrome at path for one render, with the arguments args makes for its
// profile and proxy (chromeArgs; tests leave the block out, for their controls). Its
// environment is made for it, and it runs in a process group of its own, so stop ends
// every process it started.
func start(ctx context.Context, path string, args func(profile, proxy string) []string) (*browser, error) {
	profile, err := os.MkdirTemp(tempBase(), "hitokoma-look-")
	if err != nil {
		return nil, err
	}
	b := &browser{profile: profile}
	b.proxy, err = (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		_ = os.RemoveAll(profile)
		return nil, err
	}
	go b.refuse()

	cmdR, cmdW, err := os.Pipe()
	if err != nil {
		b.cleanUp()
		return nil, err
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		_ = cmdR.Close()
		_ = cmdW.Close()
		b.cleanUp()
		return nil, err
	}
	cmd := exec.CommandContext(ctx, path, args(profile, b.proxy.Addr().String())...) //nolint:gosec // the owner's Chrome
	cmd.Dir = profile
	cmd.Env = []string{"HOME=" + profile, "TMPDIR=" + profile, "PATH=/usr/local/bin:/usr/bin:/bin", "LANG=C.UTF-8"}
	cmd.ExtraFiles = []*os.File{cmdR, outW} // fd 3 and fd 4
	// Pdeathsig ends Chrome should the hub die without stopping it.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	// A render stopped (ctx) ends every process Chrome started, as stop does.
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	if err := cmd.Start(); err != nil {
		for _, f := range []*os.File{cmdR, cmdW, outR, outW} {
			_ = f.Close()
		}
		b.cleanUp()
		return nil, err
	}
	_ = cmdR.Close()
	_ = outW.Close()
	b.cmd, b.in, b.out = cmd, cmdW, outR
	return b, nil
}

// tempBase is where profiles are made. Chrome keeps a socket in the profile, at a path
// it refuses if longer than a socket's address allows (about 107 bytes), so a temporary
// folder with a long name gives way to /tmp.
func tempBase() string {
	if base := os.TempDir(); len(base) <= 40 {
		return base
	}
	return "/tmp"
}

// refuse takes every connection the browser makes to its proxy and closes it at once.
func (b *browser) refuse() {
	for {
		c, err := b.proxy.Accept()
		if err != nil {
			return
		}
		b.tries.Add(1)
		_ = c.Close()
	}
}

// stop ends Chrome and every process it started, waits for them all, and removes what it
// kept. The proxy closes only after Chrome has exited, so nothing else can take its port
// while Chrome might still use it.
func (b *browser) stop() {
	if b.cmd != nil && b.cmd.Process != nil {
		_ = syscall.Kill(-b.cmd.Process.Pid, syscall.SIGKILL)
		_ = b.cmd.Wait()
		waitGone(b.cmd.Process.Pid, 5*time.Second)
	}
	if b.in != nil {
		_ = b.in.Close()
	}
	if b.out != nil {
		_ = b.out.Close()
	}
	b.cleanUp()
}

func (b *browser) cleanUp() {
	if b.proxy != nil {
		_ = b.proxy.Close()
	}
	_ = os.RemoveAll(b.profile)
}
