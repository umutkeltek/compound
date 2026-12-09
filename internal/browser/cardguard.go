package browser

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
)

const cardGuardUsage = "       compound browser guard [--engine agent-browser|browse] --real PATH -- ARGS...   run the browser CLI and mask card numbers, expiry and security codes in its output; refuse screenshots of a filled card form\n" +
	"       compound browser guard status [--json]   check that agent-browser and browse on PATH go through the guard\n" +
	"       compound browser guard shim --engine agent-browser|browse   print the PATH shim that sends the engine through the guard\n" +
	"       compound browser mask   mask card values in stdin and print to stdout"

const cardGuardRefuseCode = 3

var cardGuardPrecheckTimeout = 20 * time.Second

var cardPaymentFrameRe = regexp.MustCompile(`(?i)iframe[^\n]*(?:card|payment|stripe|braintree|adyen|checkout|secure|pay)`)

var agentBrowserValueFlags = map[string]bool{
	"--session": true, "--namespace": true, "--executable-path": true, "--extension": true, "--init-script": true,
	"--enable": true, "--args": true, "--user-agent": true, "--proxy": true, "--proxy-bypass": true, "--ca-cert": true,
	"--hide-scrollbars": true, "-p": true, "--provider": true, "--device": true, "--screenshot-dir": true,
	"--screenshot-quality": true, "--screenshot-format": true, "--input-mode": true, "--cdp": true, "--cdp-headers": true,
	"--color-scheme": true, "--download-path": true, "--max-output": true, "--allowed-domains": true, "--capture": true,
	"--action-policy": true, "--confirm-actions": true, "--idle-timeout": true, "--engine": true, "--model": true,
	"--config": true, "--profile": true, "--restore-save": true, "--restore-check-url": true, "--restore-check-text": true,
	"--restore-check-fn": true, "--session-name": true, "--state": true, "--headers": true, "-d": true, "--depth": true,
	"-s": true, "--selector": true,
}

var agentBrowserPrecheckDrop = map[string]bool{
	"--json": true, "--annotate": true, "--screenshot-dir": true, "--screenshot-quality": true, "--screenshot-format": true,
	"--max-output": true, "-i": true, "--interactive": true, "-c": true, "--compact": true, "-d": true, "--depth": true,
	"-s": true, "--selector": true, "--full": true, "-v": true, "--verbose": true, "-q": true, "--quiet": true,
	"--debug": true, "--confirm-interactive": true, "--relaunch": true, "--content-boundaries": true,
}

var agentBrowserSessionFlags = map[string]bool{
	"--session": true, "--namespace": true, "--profile": true, "--session-name": true, "--cdp": true, "--cdp-headers": true,
	"-p": true, "--provider": true, "--device": true, "--engine": true, "--config": true, "--auto-connect": true,
	"--action-policy": true, "--state": true,
}

var browseCaptureTools = map[string]bool{"screenshot": true, "screenshot_diff": true, "recording": true}

const browseCardProbeJS = `(()=>{const r=/card.?(num|no)|cc.?(num|csc|exp)|cvc|cvv|csc|security.?code|expir|exp.?(date|month|year)/i;let f=0;for(const e of document.querySelectorAll('input,select,textarea')){const a=[e.name,e.id,e.getAttribute('autocomplete'),e.getAttribute('aria-label'),e.getAttribute('placeholder')].join(' ');if(r.test(a)&&e.value&&String(e.value).trim())f++}let p=0;for(const i of document.querySelectorAll('iframe')){const s=[i.src,i.name,i.title].join(' ');if(/card|payment|stripe|braintree|adyen|checkout|pay/i.test(s))p++}return JSON.stringify({filled:f,frames:p})})()`

type cardGuardArgs struct {
	engine string
	real   string
	rest   []string
}

func runCardGuardCLI(args []string, in io.Reader, out, errOut io.Writer) (bool, int) {
	if len(args) == 0 {
		return false, 0
	}
	switch args[0] {
	case "mask":
		if len(args) > 1 {
			fmt.Fprintln(errOut, "usage:"+strings.TrimPrefix(cardGuardUsage, "      "))
			return true, 2
		}
		n, err := maskCardStream(in, out)
		if err != nil {
			fmt.Fprintln(errOut, "error:", err)
			return true, 1
		}
		reportCardMasks(errOut, n)
		return true, 0
	case "guard":
	default:
		return false, 0
	}
	if len(args) > 1 && args[1] == "status" {
		return true, runCardGuardStatus(args[2:], out, errOut)
	}
	if len(args) > 1 && args[1] == "shim" {
		return true, printCardGuardShim(args[2:], out, errOut)
	}
	g, err := parseCardGuardArgs(args[1:])
	if err != nil {
		fmt.Fprintln(errOut, "card-guard: error:", err)
		fmt.Fprintln(errOut, "usage:"+strings.TrimPrefix(cardGuardUsage, "      "))
		return true, 2
	}
	return true, runCardGuard(g, in, out, errOut)
}

func parseCardGuardArgs(args []string) (cardGuardArgs, error) {
	g := cardGuardArgs{engine: "agent-browser"}
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--":
			g.rest = args[i+1:]
			if g.real == "" {
				return g, errors.New("--real PATH is required")
			}
			return g, nil
		case "--engine", "--real":
			if i+1 >= len(args) || args[i+1] == "" {
				return g, fmt.Errorf("%s requires a value", args[i])
			}
			if args[i] == "--engine" {
				g.engine = args[i+1]
			} else {
				g.real = args[i+1]
			}
			i++
		default:
			return g, fmt.Errorf("unknown guard argument %q", args[i])
		}
	}
	return g, errors.New("missing -- before the browser arguments")
}

func runCardGuard(g cardGuardArgs, in io.Reader, out, errOut io.Writer) int {
	if g.engine != "agent-browser" && g.engine != "browse" {
		fmt.Fprintf(errOut, "card-guard: unknown engine %q\n", g.engine)
		return 2
	}
	if info, err := os.Stat(g.real); err != nil || info.IsDir() {
		fmt.Fprintf(errOut, "card-guard: real %s binary not found at %s; refusing to run unguarded\n", g.engine, g.real)
		return 127
	}
	if refuse, note := cardCapturePrecheck(g); note != "" {
		fmt.Fprintln(errOut, "card-guard:", note)
		if refuse {
			return cardGuardRefuseCode
		}
	}
	return runMaskedChild(g.real, g.rest, in, out, errOut, cardValueReadKnown(g))
}

func cardValueReadKnown(g cardGuardArgs) []string {
	if g.engine != "agent-browser" {
		return nil
	}
	idx := agentBrowserCommandIndex(g.rest)
	if idx < 0 || g.rest[idx] != "get" {
		return nil
	}
	var pos []string
	for _, a := range g.rest[idx+1:] {
		if !strings.HasPrefix(a, "-") {
			pos = append(pos, a)
		}
	}
	if len(pos) == 0 || (pos[0] != "value" && !(pos[0] == "attr" && len(pos) > 2 && pos[2] == "value")) {
		return nil
	}
	text, err := runCardPrecheck(g.real, agentBrowserPrecheckArgs(g.rest, idx))
	if err != nil {
		return nil
	}
	return cardFieldValues(text)
}

func runMaskedChild(real string, args []string, in io.Reader, out, errOut io.Writer, known []string) int {
	cmd := exec.Command(real, args...)
	cmd.Stdin = in
	cmd.Env = os.Environ()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		fmt.Fprintln(errOut, "card-guard: error:", err)
		return 1
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		fmt.Fprintln(errOut, "card-guard: error:", err)
		return 1
	}
	if err := cmd.Start(); err != nil {
		fmt.Fprintln(errOut, "card-guard: error:", err)
		return 127
	}
	sigs := make(chan os.Signal, 4)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	done := make(chan struct{})
	go func() {
		for {
			select {
			case s := <-sigs:
				_ = cmd.Process.Signal(s)
			case <-done:
				return
			}
		}
	}()
	var wg sync.WaitGroup
	var outN, errN int
	var errMu sync.Mutex
	lockedErr := &lockedWriter{w: errOut, mu: &errMu}
	wg.Add(2)
	go func() {
		defer wg.Done()
		outN, _ = maskCardStreamKnown(stdout, out, known)
	}()
	go func() {
		defer wg.Done()
		errN, _ = maskCardStreamKnown(stderr, lockedErr, known)
	}()
	wg.Wait()
	waitErr := cmd.Wait()
	signal.Stop(sigs)
	close(done)
	reportCardMasks(lockedErr, outN+errN)
	return childExitCode(cmd, waitErr)
}

type lockedWriter struct {
	w  io.Writer
	mu *sync.Mutex
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

func childExitCode(cmd *exec.Cmd, waitErr error) int {
	if cmd.ProcessState == nil {
		return 1
	}
	if ws, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return 128 + int(ws.Signal())
	}
	if code := cmd.ProcessState.ExitCode(); code >= 0 {
		return code
	}
	if waitErr != nil {
		return 1
	}
	return 0
}

func reportCardMasks(w io.Writer, n int) {
	if n > 0 {
		fmt.Fprintf(w, "card-guard: masked %d card value(s)\n", n)
	}
}

func maskCardStream(r io.Reader, w io.Writer) (int, error) {
	return maskCardStreamKnown(r, w, nil)
}

func maskCardStreamKnown(r io.Reader, w io.Writer, known []string) (int, error) {
	m := &cardMasker{known: known}
	br := bufio.NewReaderSize(r, 64*1024)
	for {
		chunk, err := br.ReadString('\n')
		if chunk != "" {
			body := strings.TrimRight(chunk, "\r\n")
			if _, werr := io.WriteString(w, m.line(body)+chunk[len(body):]); werr != nil {
				return m.count, werr
			}
		}
		if err == io.EOF {
			return m.count, nil
		}
		if err != nil {
			return m.count, err
		}
	}
}

func cardCapturePrecheck(g cardGuardArgs) (bool, string) {
	if g.engine == "browse" {
		return browseCapturePrecheck(g)
	}
	cmdIdx := agentBrowserCommandIndex(g.rest)
	if cmdIdx < 0 || !agentBrowserIsCapture(g.rest, cmdIdx) {
		return false, ""
	}
	pre := agentBrowserPrecheckArgs(g.rest, cmdIdx)
	text, err := runCardPrecheck(g.real, pre)
	if err != nil {
		return false, "warning: could not check the page for a filled card form before this capture (" + err.Error() + "); do not capture a checkout page with card details typed in"
	}
	if n := typedCardValues(text); n > 0 {
		return true, fmt.Sprintf("refused: the page has %d filled card value(s) (card number, expiry or security code); a screenshot, PDF or recording would show them. Clear the card fields or capture after the checkout page is gone.", n)
	}
	if cardPaymentFrameRe.MatchString(text) {
		return false, "warning: the page has a payment frame the guard cannot read; do not capture it while card details are typed in"
	}
	return false, ""
}

func agentBrowserCommandIndex(args []string) int {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			return -1
		}
		if strings.HasPrefix(a, "-") {
			if agentBrowserValueFlags[a] && i+1 < len(args) {
				i++
			}
			continue
		}
		return i
	}
	return -1
}

func agentBrowserIsCapture(args []string, cmdIdx int) bool {
	cmd := args[cmdIdx]
	sub := ""
	for _, a := range args[cmdIdx+1:] {
		if !strings.HasPrefix(a, "-") {
			sub = a
			break
		}
	}
	switch cmd {
	case "screenshot", "pdf":
		return true
	case "record":
		return sub == "start" || sub == "restart"
	case "diff":
		return sub == "screenshot"
	case "batch":
		for _, a := range args[cmdIdx+1:] {
			l := strings.ToLower(a)
			if strings.Contains(l, "screenshot") || strings.Contains(l, "pdf") || strings.Contains(l, "record") {
				return true
			}
		}
	}
	return false
}

func agentBrowserPrecheckArgs(args []string, cmdIdx int) []string {
	var pre []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			break
		}
		if i == cmdIdx || !strings.HasPrefix(a, "-") {
			continue
		}
		name := a
		if eq := strings.Index(a, "="); eq > 0 {
			name = a[:eq]
		}
		takesValue := agentBrowserValueFlags[name] && name == a && i+1 < len(args)
		keep := !agentBrowserPrecheckDrop[name] && (i < cmdIdx || agentBrowserSessionFlags[name])
		if keep {
			pre = append(pre, a)
			if takesValue {
				pre = append(pre, args[i+1])
			}
		}
		if takesValue {
			i++
		}
	}
	return append(pre, "snapshot")
}

func runCardPrecheck(real string, args []string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), cardGuardPrecheckTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, real, args...)
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "AGENT_BROWSER_MAX_OUTPUT=") {
			env = append(env, kv)
		}
	}
	cmd.Env = env
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = io.Discard
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", errors.New("page check timed out")
		}
		return "", errors.New("page check failed")
	}
	return stdout.String(), nil
}

func browseCapturePrecheck(g cardGuardArgs) (bool, string) {
	if len(g.rest) == 0 || !browseCaptureTools[g.rest[0]] {
		return false, ""
	}
	if g.rest[0] == "recording" && !browseRecordingStarts(g.rest[1:]) {
		return false, ""
	}
	tab := ""
	for i := 1; i < len(g.rest); i++ {
		if g.rest[i] == "--tab" && i+1 < len(g.rest) {
			tab = g.rest[i+1]
		} else if strings.HasPrefix(g.rest[i], "--tab=") {
			tab = strings.TrimPrefix(g.rest[i], "--tab=")
		}
	}
	if tab == "" {
		return false, "warning: no --tab given, so the guard could not check the page for a filled card form; do not capture a checkout page with card details typed in"
	}
	text, err := runCardPrecheck(g.real, []string{"eval", tab, browseCardProbeJS})
	if err != nil {
		return false, "warning: could not check the page for a filled card form before this capture (" + err.Error() + "); do not capture a checkout page with card details typed in"
	}
	filled, frames, ok := parseBrowseProbe(text)
	if !ok {
		return false, "warning: could not read the page check result; do not capture a checkout page with card details typed in"
	}
	if filled > 0 {
		return true, fmt.Sprintf("refused: the page has %d filled card field(s) (card number, expiry or security code); a screenshot or recording would show them. Clear the card fields or capture after the checkout page is gone.", filled)
	}
	if frames > 0 {
		return false, "warning: the page has a payment frame the guard cannot read; do not capture it while card details are typed in"
	}
	return false, ""
}

func browseRecordingStarts(args []string) bool {
	for _, a := range args {
		if a == "stop" || a == "--action=stop" {
			return false
		}
	}
	return true
}

var browseProbeRe = regexp.MustCompile(`\\?"filled\\?"\s*:\s*(\d+)\s*,\s*\\?"frames\\?"\s*:\s*(\d+)`)

func parseBrowseProbe(text string) (int, int, bool) {
	m := browseProbeRe.FindStringSubmatch(text)
	if m == nil {
		return 0, 0, false
	}
	var filled, frames int
	fmt.Sscan(m[1], &filled)
	fmt.Sscan(m[2], &frames)
	return filled, frames, true
}

type cardGuardEngineStatus struct {
	Engine  string `json:"engine"`
	Path    string `json:"path,omitempty"`
	Guarded bool   `json:"guarded"`
	Problem string `json:"problem,omitempty"`
}

func runCardGuardStatus(args []string, out, errOut io.Writer) int {
	asJSON := false
	for _, a := range args {
		if a != "--json" {
			fmt.Fprintf(errOut, "unknown guard status argument %q\n", a)
			return 2
		}
		asJSON = true
	}
	var rows []cardGuardEngineStatus
	ok := true
	for _, engine := range []string{"agent-browser", "browse"} {
		row := cardGuardEngineStatusFor(engine)
		ok = ok && row.Guarded
		rows = append(rows, row)
	}
	if asJSON {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		_ = enc.Encode(map[string]any{"ok": ok, "engines": rows})
	} else {
		for _, r := range rows {
			state := "guarded"
			if !r.Guarded {
				state = "NOT GUARDED: " + r.Problem
			}
			fmt.Fprintf(out, "%s: %s (%s)\n", r.Engine, state, r.Path)
		}
	}
	if !ok {
		return 1
	}
	return 0
}

func cardGuardEngineStatusFor(engine string) cardGuardEngineStatus {
	row := cardGuardEngineStatus{Engine: engine}
	path, err := exec.LookPath(engine)
	if err != nil {
		row.Problem = "not on PATH"
		return row
	}
	row.Path = path
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
		row.Problem = "PATH entry is a link to the real binary, not the guard"
		return row
	}
	f, err := os.Open(path)
	if err != nil {
		row.Problem = "cannot read PATH entry"
		return row
	}
	defer f.Close()
	head := make([]byte, 4096)
	n, _ := io.ReadFull(f, head)
	text := string(head[:n])
	if !strings.HasPrefix(text, "#!") || !strings.Contains(text, "browser guard") || !strings.Contains(text, "--engine "+engine) {
		row.Problem = "PATH entry does not call compound browser guard"
		return row
	}
	row.Guarded = true
	return row
}

var cardGuardRealDefaults = map[string]string{
	"agent-browser": "$HOME/.bun/install/global/node_modules/agent-browser/bin/agent-browser-darwin-arm64",
	"browse":        "$HOME/.local/bin/browse",
}

func printCardGuardShim(args []string, out, errOut io.Writer) int {
	if len(args) != 2 || args[0] != "--engine" || cardGuardRealDefaults[args[1]] == "" {
		fmt.Fprintln(errOut, "usage: compound browser guard shim --engine agent-browser|browse")
		return 2
	}
	fmt.Fprint(out, cardGuardShim(args[1], cardGuardRealDefaults[args[1]]))
	return 0
}

func cardGuardShim(engine, real string) string {
	return "#!/bin/sh\n" +
		"real=\"" + real + "\"\n" +
		"guard=\"$HOME/.local/bin/compound\"\n" +
		"if [ ! -x \"$guard\" ]; then echo \"" + engine + ": the card guard ($guard) is missing; refusing to run unguarded\" >&2; exit 127; fi\n" +
		"exec \"$guard\" browser guard --engine " + engine + " --real \"$real\" -- \"$@\"\n"
}
