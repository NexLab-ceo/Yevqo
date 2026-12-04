// Package agent — часть Yevqo, которая работает на телефонах пользователей.
// Этот файл: запуск/остановка процессов (PHP, Go, Node.js и встроенная Go-раздача статики).
package agent

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"veltrix/internal/shared"
)

// Process — запущенный процесс сайта.
type Process struct {
	SiteID  string
	PID     int
	Port    int
	Runtime string
	LogPath string
	Cmd     *exec.Cmd
}

// ProcessManager — менеджер запущенных процессов.
type ProcessManager struct {
	// operationMu prevents lifecycle, build and release mutations from interleaving.
	operationMu sync.Mutex
	envMu sync.Mutex
	
	mu sync.RWMutex
	DataRoot string
	BuildRunner *AndroidBuildRunner
	registry *ProcessRegistry
	registryErr error
	logEmitter func(string, string)
	statusEmitter func(string, string, int)
	procs    map[string]*Process // key = siteID
	proxies map[string]*deploymentProxy // stable public listener per blue-green site
	restartMu sync.Mutex
	restartAttempts map[string]int
	intentionalStops map[string]bool
	jobMu sync.Mutex
	deploymentJobs map[string]*deploymentJob
	deploymentEmitter func(shared.DeploymentJobEvent)
}

// NewProcessManager создаёт менеджер.
func NewProcessManager(dataRoot string) *ProcessManager {
 m := &ProcessManager{DataRoot:dataRoot, BuildRunner:NewAndroidBuildRunner(dataRoot), procs:make(map[string]*Process), proxies:make(map[string]*deploymentProxy), restartAttempts:make(map[string]int), intentionalStops:make(map[string]bool)}
 m.registry, m.registryErr = NewProcessRegistry(dataRoot)
 if m.registryErr == nil {
  // Reconcile interrupted release activation before adopting process records.
  m.recoverDeploymentTransactions()
  m.restoreProcesses()
  go m.watchProcesses()
 }
 return m
}

// SetLogEmitter installs a non-blocking best-effort callback for process output.
// SetStatusEmitter reports lifecycle transitions to the Control Plane.
func (m *ProcessManager) SetStatusEmitter(emit func(siteID, status string, pid int)) {
	m.mu.Lock()
	m.statusEmitter = emit
	m.mu.Unlock()
}

func (m *ProcessManager) SetLogEmitter(emit func(siteID, line string)) {
	m.mu.Lock()
	m.logEmitter = emit
	processes := make([]*Process, 0, len(m.procs))
	for _, process := range m.procs {
		if isAlive(process.PID) { processes = append(processes, process) }
	}
	m.mu.Unlock()

	// Resume streaming for processes restored from the durable registry after
	// an Agent restart. Start at EOF to avoid replaying old log history.
	for _, process := range processes {
		info, err := os.Stat(process.LogPath)
		if err != nil { continue }
		go m.streamLogFile(process.SiteID, process.LogPath, info.Size(), process.PID, emit)
	}
}

func (m *ProcessManager) streamLogFile(siteID, logPath string, offset int64, pid int, emit func(string, string)) {
	file, err := os.Open(logPath)
	if err != nil { return }
	defer file.Close()
	ticker := time.NewTicker(150 * time.Millisecond)
	defer ticker.Stop()
	pending := make([]byte, 0, 4096)
	for {
		if info, statErr := file.Stat(); statErr == nil && info.Size() < offset {
			offset = 0
			pending = pending[:0]
		}
		buffer := make([]byte, 4096)
		n, readErr := file.ReadAt(buffer, offset)
		if n > 0 {
			offset += int64(n)
			pending = append(pending, buffer[:n]...)
			for {
				i := strings.IndexByte(string(pending), '\n')
				if i < 0 { break }
				line := strings.TrimSuffix(string(pending[:i]), "\r")
				pending = append([]byte(nil), pending[i+1:]...)
				if emit != nil { emit(siteID, line) }
			}
			if len(pending) > 8192 {
				if emit != nil { emit(siteID, string(pending[:8192])) }
				pending = append([]byte(nil), pending[8192:]...)
			}
		}
		if readErr != nil && readErr != io.EOF { return }
		m.mu.RLock()
		process, managed := m.procs[siteID]
		stillManaged := managed && process.PID == pid
		m.mu.RUnlock()
		if !stillManaged || !isAlive(pid) {
			if len(pending) > 0 && emit != nil { emit(siteID, string(pending)) }
			return
		}
		<-ticker.C
	}
}

// ============================================================
// START
// ============================================================

// StartSite запускает сайт и возвращает PID.
//
// Параметры:
//   - siteID:  "blog"
//   - path:    "sites/blog" (относительно DataRoot)
//   - port:    8000
//   - runtime: "php", "go", "static"
func validSiteID(siteID string) bool {
	if len(siteID) < 1 || len(siteID) > 64 { return false }
	for _, r := range siteID {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_') { return false }
	}
	return true
}

func safeSiteDirectory(dataRoot, siteID string) (string, error) {
	if !validSiteID(siteID) { return "", fmt.Errorf("invalid site id") }
	root := filepath.Join(dataRoot, "sites")
	target := filepath.Join(root, siteID)
	absRoot, err := filepath.Abs(root); if err != nil { return "", err }
	absTarget, err := filepath.Abs(target); if err != nil { return "", err }
	if info, statErr := os.Lstat(absRoot); statErr == nil && info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("sites directory must not be a symlink")
	} else if statErr != nil && !os.IsNotExist(statErr) {
		return "", fmt.Errorf("inspect sites directory: %w", statErr)
	}
	if info, statErr := os.Lstat(absTarget); statErr == nil && info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("site directory must not be a symlink")
	} else if statErr != nil && !os.IsNotExist(statErr) {
		return "", fmt.Errorf("inspect site directory: %w", statErr)
	}
	rel, err := filepath.Rel(absRoot, absTarget)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("site path is outside the sites directory")
	}
	if resolvedRoot, e := filepath.EvalSymlinks(absRoot); e == nil {
		if resolvedDataRoot, de := filepath.EvalSymlinks(dataRoot); de == nil {
			rootRel, re := filepath.Rel(resolvedDataRoot, resolvedRoot)
			if re != nil || rootRel == ".." || strings.HasPrefix(rootRel, ".."+string(filepath.Separator)) { return "", fmt.Errorf("sites directory resolves outside the agent data directory") }
		}
		if resolvedTarget, e := filepath.EvalSymlinks(absTarget); e == nil {
			rel, e := filepath.Rel(resolvedRoot, resolvedTarget)
			if e != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) { return "", fmt.Errorf("site path resolves outside the sites directory") }
		}
	}
	return absTarget, nil
}

// CancelBuild requests cancellation without taking operationMu: the build itself
// holds that lock until its child process group has exited.
func (m *ProcessManager) CancelBuild() error {
	if m.BuildRunner == nil || !m.BuildRunner.Cancel() {
		return fmt.Errorf("no build is currently running")
	}
	return nil
}

// AnalyzeSiteBuild inspects a configured site root without executing project code.
func (m *ProcessManager) AnalyzeSiteBuild(siteID, rootDir string) (BuildPlan, error) {
	m.operationMu.Lock()
	defer m.operationMu.Unlock()
	if !validSiteID(siteID) {
		return BuildPlan{}, fmt.Errorf("invalid site id")
	}
	siteRoot, err := safeSiteDirectory(m.DataRoot, siteID)
	if err != nil {
		return BuildPlan{}, err
	}
	if rootDir == "" {
		rootDir = "."
	}
	if filepath.IsAbs(rootDir) || strings.Contains(rootDir, "\\") {
		return BuildPlan{}, fmt.Errorf("root directory must stay inside the site")
	}
	clean := filepath.Clean(rootDir)
	if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return BuildPlan{}, fmt.Errorf("root directory must stay inside the site")
	}
	target := siteRoot
	if clean != "." {
		target = filepath.Join(siteRoot, clean)
	}
	resolvedSite, err := filepath.EvalSymlinks(siteRoot)
	if err != nil {
		return BuildPlan{}, fmt.Errorf("site directory not found: %w", err)
	}
	resolvedTarget, err := filepath.EvalSymlinks(target)
	if err != nil {
		return BuildPlan{}, fmt.Errorf("project root not found: %w", err)
	}
	rel, err := filepath.Rel(resolvedSite, resolvedTarget)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return BuildPlan{}, fmt.Errorf("project root resolves outside the site")
	}
	plan, err := AnalyzeProject(resolvedTarget)
	if err != nil {
		return BuildPlan{}, err
	}
	plan.Root = clean
	return plan, nil
}

func (m *ProcessManager) CreateSite(siteID string, port int, runtime string) error {
	m.operationMu.Lock()
	defer m.operationMu.Unlock()
	if !validSiteID(siteID) { return fmt.Errorf("invalid site id") }
	if port < 1024 || port > 65535 { return fmt.Errorf("port must be between 1024 and 65535") }
	if runtime != "php" && runtime != "go" && runtime != "static" && runtime != "nodejs" && runtime != "custom" { return fmt.Errorf("unsupported runtime: %s", runtime) }
	target, err := safeSiteDirectory(m.DataRoot, siteID)
	if err != nil { return err }
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil { return fmt.Errorf("create sites directory: %w", err) }
	if err := os.Mkdir(target, 0o750); err != nil {
		if os.IsExist(err) { return fmt.Errorf("site directory already exists") }
		return fmt.Errorf("create site directory: %w", err)
	}
	fileName, body := "index.php", "<?php\n// Your Yevqo website starts here.\necho 'Hello from Yevqo';\n"
	if runtime == "custom" { return nil }
	if runtime == "static" { fileName, body = "index.html", "<!doctype html>\n<html lang=\"en\"><meta charset=\"utf-8\"><title>Yevqo site</title><h1>Your site is ready</h1></html>\n" }
	if runtime == "go" {
		goMod := "module yevqo-site\n\ngo 1.22\n"
		mainGo := `package main

import (
	"log"
	"net/http"
	"os"
)

func main() {
	port := os.Getenv("PORT")
	if port == "" { port = "8000" }
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<!doctype html><html lang='en'><meta charset='utf-8'><title>Yevqo Go app</title><h1>Hello from Yevqo + Go</h1></html>"))
	})
	log.Printf("listening on 127.0.0.1:%s", port)
	log.Fatal(http.ListenAndServe("127.0.0.1:"+port, mux))
}
`
		if err := os.WriteFile(filepath.Join(target, "go.mod"), []byte(goMod), 0o640); err != nil { _ = os.RemoveAll(target); return fmt.Errorf("create Go module: %w", err) }
		if err := os.WriteFile(filepath.Join(target, "main.go"), []byte(mainGo), 0o640); err != nil { _ = os.RemoveAll(target); return fmt.Errorf("create Go starter application: %w", err) }
		return nil
	}
	if runtime == "nodejs" {
		packageJSON := "{\n  \"name\": \"yevqo-site\",\n  \"version\": \"1.0.0\",\n  \"private\": true,\n  \"scripts\": { \"start\": \"node server.js\" }\n}\n"
		if err := os.WriteFile(filepath.Join(target, "package.json"), []byte(packageJSON), 0o640); err != nil { _ = os.RemoveAll(target); return fmt.Errorf("create Node.js package manifest: %w", err) }
		server := "const http = require('http');\nconst host = process.env.HOST || '127.0.0.1';\nconst port = Number(process.env.PORT || 3000);\nhttp.createServer((_req, res) => { res.writeHead(200, { 'content-type': 'text/plain; charset=utf-8' }); res.end('Hello from Yevqo'); }).listen(port, host);\n"
		if err := os.WriteFile(filepath.Join(target, "server.js"), []byte(server), 0o640); err != nil { _ = os.RemoveAll(target); return fmt.Errorf("create Node.js starter server: %w", err) }
		return nil
	}
	f, err := os.OpenFile(filepath.Join(target, fileName), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o640)
	if err != nil { _ = os.RemoveAll(target); return fmt.Errorf("create starter file: %w", err) }
	if _, err := f.WriteString(body); err != nil { f.Close(); _ = os.RemoveAll(target); return fmt.Errorf("write starter file: %w", err) }
	if err := f.Close(); err != nil { _ = os.RemoveAll(target); return fmt.Errorf("close starter file: %w", err) }
	return nil
}


// androidFallbackShell returns Android's system shell only inside Termux.
func runCommandOutputWithFallback(ctx context.Context, cmd *exec.Cmd) ([]byte, error) {
	return runCommandOutputWithFallbackUsing(ctx, cmd, androidFallbackShell(), func(candidate *exec.Cmd) ([]byte, error) {
		return candidate.Output()
	})
}

func runCommandOutputWithFallbackUsing(ctx context.Context, cmd *exec.Cmd, fallbackShell string, run func(*exec.Cmd) ([]byte, error)) ([]byte, error) {
	output, err := run(cmd)
	if (!errors.Is(err, syscall.EACCES) && !isShellExecPermissionDenied(err, output)) || fallbackShell == "" {
		return output, err
	}
	args := []string{"-c", "exec \"$@\"", "yevqo-exec", cmd.Path}
	if len(cmd.Args) > 1 {
		args = append(args, cmd.Args[1:]...)
	}
	fallback := exec.CommandContext(ctx, fallbackShell, args...)
	fallback.Dir = cmd.Dir
	fallback.Env = cmd.Env
	fallback.Stdin = cmd.Stdin
	fallback.SysProcAttr = cmd.SysProcAttr
	fallback.ExtraFiles = cmd.ExtraFiles
	fallback.WaitDelay = cmd.WaitDelay
	fallbackOutput, fallbackErr := run(fallback)
	if fallbackErr != nil {
		return fallbackOutput, fmt.Errorf("direct command execution denied: %v; Android shell fallback failed: %w", err, fallbackErr)
	}
	return fallbackOutput, nil
}

func runCommandCombinedOutputWithFallback(ctx context.Context, cmd *exec.Cmd) ([]byte, error) {
	return runCommandCombinedOutputWithFallbackUsing(ctx, cmd, androidFallbackShell(), func(candidate *exec.Cmd) ([]byte, error) {
		return candidate.CombinedOutput()
	})
}

func runCommandCombinedOutputWithFallbackUsing(ctx context.Context, cmd *exec.Cmd, fallbackShell string, run func(*exec.Cmd) ([]byte, error)) ([]byte, error) {
	output, err := run(cmd)
	if (!errors.Is(err, syscall.EACCES) && !isShellExecPermissionDenied(err, output)) || fallbackShell == "" {
		return output, err
	}
	args := []string{"-c", "exec \"$@\"", "yevqo-exec", cmd.Path}
	if len(cmd.Args) > 1 {
		args = append(args, cmd.Args[1:]...)
	}
	fallback := exec.CommandContext(ctx, fallbackShell, args...)
	fallback.Dir = cmd.Dir
	fallback.Env = cmd.Env
	fallback.Stdin = cmd.Stdin
	fallback.SysProcAttr = cmd.SysProcAttr
	fallback.ExtraFiles = cmd.ExtraFiles
	fallback.WaitDelay = cmd.WaitDelay
	fallbackOutput, fallbackErr := run(fallback)
	if fallbackErr != nil {
		return fallbackOutput, fmt.Errorf("direct command execution denied: %v; Android shell fallback failed: %w", err, fallbackErr)
	}
	return fallbackOutput, nil
}

func androidFallbackShell() string {
	if runtime.GOOS != "android" && os.Getenv("PREFIX") == "" {
		return ""
	}
	if info, err := os.Stat("/system/bin/sh"); err == nil && info.Mode().IsRegular() {
		return "/system/bin/sh"
	}
	return ""
}

// startCommandWithFallback starts a runtime directly first. Android can deny
// execve for Termux package binaries in background/service contexts even when
// the same command works interactively. On EACCES only, retry with the system
// shell and positional arguments (never interpolate project-controlled text).
// The shell execs the target, preserving the PID and process-group semantics.
func startCommandWithFallback(cmd *exec.Cmd, fallbackShell string) (*exec.Cmd, error) {
	return startCommandWithFallbackUsing(cmd, fallbackShell, func(candidate *exec.Cmd) error {
		return candidate.Start()
	})
}

func startCommandWithFallbackContext(ctx context.Context, cmd *exec.Cmd) (*exec.Cmd, error) {
	return startCommandWithFallbackFactory(cmd, androidFallbackShell(), func(name string, args ...string) *exec.Cmd {
		return exec.CommandContext(ctx, name, args...)
	}, func(candidate *exec.Cmd) error {
		return candidate.Start()
	})
}

func startCommandWithFallbackUsing(cmd *exec.Cmd, fallbackShell string, start func(*exec.Cmd) error) (*exec.Cmd, error) {
	return startCommandWithFallbackFactory(cmd, fallbackShell, exec.Command, start)
}

func runCommandWithFallbackContext(ctx context.Context, cmd *exec.Cmd) error {
	started, err := startCommandWithFallbackContext(ctx, cmd)
	if err != nil {
		return err
	}
	return started.Wait()
}

func startCommandWithFallbackFactory(cmd *exec.Cmd, fallbackShell string, command func(string, ...string) *exec.Cmd, start func(*exec.Cmd) error) (*exec.Cmd, error) {
	if err := start(cmd); err == nil {
		return cmd, nil
	} else if !errors.Is(err, syscall.EACCES) || fallbackShell == "" {
		return nil, err
	} else {
		if _, statErr := os.Stat(fallbackShell); statErr != nil {
			return nil, fmt.Errorf("direct execution denied: %v; fallback shell unavailable: %w", err, statErr)
		}
		args := []string{"-c", `exec "$@"`, "yevqo-runtime", cmd.Path}
		if len(cmd.Args) > 1 {
			args = append(args, cmd.Args[1:]...)
		}
		fallback := command(fallbackShell, args...)
		fallback.Dir = cmd.Dir
		fallback.Env = cmd.Env
		fallback.Stdin = cmd.Stdin
		fallback.Stdout = cmd.Stdout
		fallback.Stderr = cmd.Stderr
		fallback.SysProcAttr = cmd.SysProcAttr
		fallback.ExtraFiles = cmd.ExtraFiles
		fallback.WaitDelay = cmd.WaitDelay
		if cmd.Cancel != nil {
			fallback.Cancel = func() error {
				if fallback.Process == nil || !isAlive(fallback.Process.Pid) {
					return os.ErrProcessDone
				}
				if cmd.SysProcAttr != nil && cmd.SysProcAttr.Setpgid {
					return killProcessGroup(fallback.Process.Pid, fallback.Process.Pid)
				}
				return fallback.Process.Kill()
			}
		}
		if fallbackErr := start(fallback); fallbackErr != nil {
			return nil, fmt.Errorf("direct execution denied: %v; Android shell fallback failed: %w", err, fallbackErr)
		}
		return fallback, nil
	}
}

// nodeStartCommand selects a local Node package manager without invoking a shell.
func nodeStartCommand(root string) (*exec.Cmd, error) {
	for _, candidate := range []struct{ lock, bin string }{
		{"bun.lock", "bun"}, {"bun.lockb", "bun"},
		{"pnpm-lock.yaml", "pnpm"}, {"yarn.lock", "yarn"},
	} {
		if _, err := os.Stat(filepath.Join(root, candidate.lock)); err == nil {
			if _, err := exec.LookPath(candidate.bin); err != nil { return nil, fmt.Errorf("%s is required by this Node.js project but is not installed", candidate.bin) }
			return exec.Command(candidate.bin, "run", "start"), nil
		}
	}
	if _, err := exec.LookPath("npm"); err != nil { return nil, fmt.Errorf("npm is required to start this Node.js project but is not installed") }
	return exec.Command("npm", "run", "start"), nil
}

func validManagedEnvironmentKey(key string) bool {
	if key == "" || len(key) > 64 { return false }
	for i, r := range key {
		if !((r >= 'A' && r <= 'Z') || r == '_' || (i > 0 && r >= '0' && r <= '9')) { return false }
	}
	switch key {
	case "DB_CONNECTION", "DB_HOST", "DB_PORT", "DB_SSLMODE", "DB_SSL_CA", "DB_DATABASE", "DB_USERNAME", "DB_PASSWORD", "VELTRIX_DATABASES":
		return true
	case "PATH", "HOME", "PREFIX", "TMPDIR", "LD_PRELOAD", "LD_LIBRARY_PATH", "PORT", "HOST":
		return false
	}
	return !strings.HasPrefix(key, "DB_") && !strings.HasPrefix(key, "VELTRIX_")
}

func (m *ProcessManager) StartSite(siteID, path string, port int, runtime string) (int, error) {
	return m.StartSiteWithEnv(siteID, path, port, runtime, nil)
}

func (m *ProcessManager) StartSiteWithEnv(siteID, path string, port int, runtime string, extraEnv map[string]string) (int, error) {
 return m.StartSiteWithEnvAndCommand(siteID, path, port, runtime, extraEnv, "")
}

func (m *ProcessManager) StartSiteWithCommand(siteID, path string, port int, runtime, startCommand string) (int, error) {
 return m.StartSiteWithEnvAndCommand(siteID, path, port, runtime, nil, startCommand)
}

func (m *ProcessManager) StartSiteWithEnvAndCommand(siteID, path string, port int, runtime string, extraEnv map[string]string, startCommand string) (int, error) {
 m.operationMu.Lock()
 defer m.operationMu.Unlock()
 return m.startSiteWithCommandLocked(siteID, path, port, runtime, extraEnv, startCommand)
}

func (m *ProcessManager) startSiteWithEnvLocked(siteID, path string, port int, runtime string, extraEnv map[string]string) (int, error) {
	return m.startSiteWithCommandLocked(siteID, path, port, runtime, extraEnv, "")
}

func (m *ProcessManager) startSiteWithCommandLocked(siteID, path string, port int, runtime string, extraEnv map[string]string, startCommand string) (int, error) {
	if !validSiteID(siteID) { return 0, fmt.Errorf("invalid site id") }
	if port < 1024 || port > 65535 { return 0, fmt.Errorf("port must be between 1024 and 65535") }
	
	cleanPath := filepath.Clean(path)
	expectedPath := filepath.Join("sites", siteID)
	if filepath.IsAbs(path) || (cleanPath != expectedPath && !strings.HasPrefix(cleanPath, expectedPath+string(filepath.Separator))) {
		return 0, fmt.Errorf("site path must be inside sites/<site_id>")
	}
	// Проверяем, что процесс ещё не запущен.
	m.mu.RLock()
	p, alreadyManaged := m.procs[siteID]
	m.mu.RUnlock()
	if alreadyManaged && isAlive(p.PID) {
		return p.PID, fmt.Errorf("site %s is already running (pid %d)", siteID, p.PID)
	}

	// Resolve the requested root directory strictly inside this site's directory.
	siteRoot, err := safeSiteDirectory(m.DataRoot, siteID)
	if err != nil { return 0, err }
	relativeRoot := strings.TrimPrefix(cleanPath, expectedPath)
	relativeRoot = strings.TrimPrefix(relativeRoot, string(filepath.Separator))
	absPath := siteRoot
	if relativeRoot != "" { absPath = filepath.Join(siteRoot, relativeRoot) }
	resolvedSite, err := filepath.EvalSymlinks(siteRoot)
	if err != nil { return 0, fmt.Errorf("resolve site directory: %w", err) }
	resolvedPath, err := filepath.EvalSymlinks(absPath)
	if err != nil { return 0, fmt.Errorf("site root directory not found: %w", err) }
	rel, err := filepath.Rel(resolvedSite, resolvedPath)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return 0, fmt.Errorf("site root directory resolves outside the site")
	}

	// Apply non-secret runtime defaults from the canonical manifest.
 manifest,manifestFound,manifestErr:=readYevqoManifest(absPath)
 manifestEnvironment:=map[string]string{}
 if manifestErr!=nil{return 0,manifestErr}
 if manifestFound{
  if manifest.Root!=""&&manifest.Root!="."{resolvedRoot,rootErr:=safeAndroidBuildRoot(absPath,manifest.Root);if rootErr!=nil{return 0,fmt.Errorf("resolve yevqo.yml project.root: %w",rootErr)};absPath=resolvedRoot}
  if startCommand==""&&manifest.Start!=""{startCommand=manifest.Start}
  if manifest.Port>0&&port!=manifest.Port{return 0,fmt.Errorf("requested port %d does not match yevqo.yml run.port %d",port,manifest.Port)}
  manifestEnvironment=manifest.Environment
 }
 if runtime!="php"&&runtime!="go"&&runtime!="static"&&runtime!="nodejs"&&!(runtime=="custom"&&startCommand!=""){return 0,fmt.Errorf("unsupported runtime: %s (custom runtime requires a start command)",runtime)}
 // Refuse a port already occupied by another process.
	listener, listenErr := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if listenErr != nil { return 0, fmt.Errorf("port %d is already in use", port) }
	_ = listener.Close()

	// Лог-файл.
	logDir := filepath.Join(m.DataRoot, "logs")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		return 0, fmt.Errorf("create logs dir: %w", err)
	}
	logPath := filepath.Join(logDir, siteID+".log")

	// Rotate old output before opening the next process log.
	if err := rotateSiteLog(logPath); err != nil { return 0, err }

	// Открываем лог для записи (append).
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return 0, fmt.Errorf("open log: %w", err)
	}

	// Формируем команду в зависимости от runtime. Custom argv is never passed through a shell.
	var cmd *exec.Cmd
	if startCommand != "" {
		cmd, err = parseCustomStartCommand(absPath, startCommand)
		if err != nil { logFile.Close(); return 0, err }
		cmd.Dir = absPath
	} else {
	switch runtime {
	case "php":
		cmd = exec.Command("php", "-S", fmt.Sprintf("127.0.0.1:%d", port), "-t", ".")
		cmd.Dir = absPath
	case "go":
		// Для Go предполагаем, что бинарник уже собран в папке сайта.
		binary := filepath.Join(absPath, "site")
		if _, err := os.Stat(binary); err != nil {
			// The built-in Go provider emits veltrix-app; retain compatibility
			// with existing manually supplied "site" binaries.
			binary = filepath.Join(absPath, "veltrix-app")
			if _, fallbackErr := os.Stat(binary); fallbackErr != nil {
				logFile.Close()
				return 0, fmt.Errorf("go binary not found: expected site or veltrix-app in %s (build it first)", absPath)
			}
		}
		cmd = exec.Command(binary)
		cmd.Dir = absPath
		cmd.Env = append(os.Environ(), fmt.Sprintf("PORT=%d", port))
	case "nodejs":
		cmd, err = nodeStartCommand(absPath)
		if err != nil { logFile.Close(); return 0, err }
		cmd.Dir = absPath
	case "static":
		// Статические сайты обслуживаются отдельным процессом этого же Go Agent.
		// Порт уже проверен по yevqo.yml run.port выше и не зашит в сервер.
		executable, executableErr := os.Executable()
		if executableErr != nil {
			logFile.Close()
			return 0, fmt.Errorf("resolve Agent executable for static server: %w", executableErr)
		}
		cmd = exec.Command(executable, "__serve-static", "--root", absPath, "--port", strconv.Itoa(port))
		cmd.Dir = absPath
	default:
		logFile.Close()
		return 0, fmt.Errorf("unsupported runtime: %s", runtime)
	}
	}

	// Keep secrets encrypted on the Agent so a crash-loop restart or Agent
	// restart can re-inject them without storing plaintext in the process registry.
	if extraEnv == nil {
		var envErr error
		extraEnv, envErr = m.loadSiteEnvironment(siteID)
		if envErr != nil { logFile.Close(); return 0, fmt.Errorf("load protected site environment: %w", envErr) }
	} else {
		if envErr := m.saveSiteEnvironment(siteID, extraEnv); envErr != nil { logFile.Close(); return 0, fmt.Errorf("persist protected site environment: %w", envErr) }
	}
 // Config-defined values are defaults; protected values explicitly set in the
 // dashboard take precedence and remain stored in the encrypted site secret store.
 if len(manifestEnvironment)>0{
  if extraEnv==nil{extraEnv=map[string]string{}}
  for key,value:=range manifestEnvironment{if _,exists:=extraEnv[key];!exists{extraEnv[key]=value}}
 }
	// Environment values are injected into this site's process only; no .env file is modified.
	env := append([]string{}, os.Environ()...)
	for key, value := range extraEnv {
		if !validManagedEnvironmentKey(key) {
			logFile.Close()
			return 0, fmt.Errorf("unsupported managed environment key: %s", key)
		}
		if strings.IndexByte(value, 0) >= 0 || len(value) > 16384 {
			logFile.Close()
			return 0, fmt.Errorf("invalid managed environment value")
		}
		env = append(env, key+"="+value)
	}
	if runtime == "go" || runtime == "nodejs" || startCommand != "" { env = append(env, fmt.Sprintf("PORT=%d", port)) }
	if runtime == "nodejs" || startCommand != "" { env = append(env, "HOST=127.0.0.1") }
	cmd.Env = env

	// Keep process output attached directly to the file. The Agent tails the
	// file separately so child processes never inherit a Go-managed output pipe.
	logInfo, _ := logFile.Stat()
	logStartOffset := int64(0)
	if logInfo != nil { logStartOffset = logInfo.Size() }
	cmd.Stdout = logFile
	cmd.Stderr = logFile

	// Отвязываем от родителя (чтобы не умер при рестарте агента).
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setpgid: true, // своя process group
	}

	// Запускаем. Android may deny direct execve of Termux binaries from
	// background Agent contexts; retry only EACCES through /system/bin/sh.
	startedCmd, startErr := startCommandWithFallback(cmd, androidFallbackShell())
	if startErr != nil {
		logFile.Close()
		return 0, fmt.Errorf("start %s: %w", runtime, startErr)
	}
	cmd = startedCmd

	// Wait for TCP readiness rather than assuming a fixed startup delay.
	pid := cmd.Process.Pid
	readinessTimeout := 5 * time.Second
	if runtime == "nodejs" { readinessTimeout = 20 * time.Second }
	var readinessErr error
 if manifestFound && manifest.HealthcheckPath!="" { readinessErr=waitForHTTP(port,manifest.HealthcheckPath,readinessTimeout) } else { readinessErr=waitForTCP(port,readinessTimeout) }
 if readinessErr != nil || !isAlive(pid) {
  err:=readinessErr
		// A process that never becomes ready must not remain unmanaged.
		if isAlive(pid) {
			if stopErr := killProcessGroup(pid, pid); stopErr != nil {
				fmt.Fprintf(logFile, "failed to stop process after readiness failure: %v\\n", stopErr)
			}
		}
		go cmd.Wait() // Reap the child even when startup fails.
		_ = logFile.Close()
		if err != nil {
			return 0, fmt.Errorf("process failed readiness check (check %s): %w", logPath, err)
		}
		return 0, fmt.Errorf("process exited before becoming ready (check %s)", logPath)
	}

	// Persist verified process identity before exposing it as managed.
	startToken, identityErr := processStartToken(pid)
	if identityErr != nil {
		_ = killProcessGroup(pid, pid)
		go cmd.Wait()
		logFile.Close()
		return 0, fmt.Errorf("capture process identity: %w", identityErr)
	}
	if m.registryErr != nil {
		_ = killProcessGroup(pid, pid)
		go cmd.Wait()
		logFile.Close()
		return 0, fmt.Errorf("process registry unavailable: %w", m.registryErr)
	}
	restartPolicy, policyErr := m.GetRestartPolicy(siteID)
	if policyErr != nil { _ = killProcessGroup(pid, pid); go cmd.Wait(); _ = logFile.Close(); return 0, fmt.Errorf("load restart policy: %w", policyErr) }
	record := ProcessRecord{SiteID:siteID, PID:pid, ProcessGroup:pid, Port:port, Runtime:runtime, WorkingDir:absPath, LogPath:logPath, StartedAt:time.Now().UTC(), StartToken:startToken, RunPath:cleanPath, RestartPolicy:restartPolicy, StartCommand:startCommand}
	if err := m.registry.Save(record); err != nil {
		_ = killProcessGroup(pid, pid)
		go cmd.Wait()
		logFile.Close()
		return 0, fmt.Errorf("persist process record: %w", err)
	}
	m.mu.Lock()
	m.procs[siteID] = &Process{
		SiteID:  siteID,
		PID:     pid,
		Port:    port,
		Runtime: runtime,
		LogPath: logPath,
		Cmd:     cmd,
	}
	m.mu.Unlock()

	// Keep a waiter attached while the Agent is alive so exited children are reaped.
	go m.waitForProcessExit(siteID, pid, startToken, cmd)
	m.mu.RLock()
	emitLog := m.logEmitter
	m.mu.RUnlock()
	go m.streamLogFile(siteID, logPath, logStartOffset, pid, emitLog)
	go m.watchLogRotation(siteID, logPath, pid)
 if manifestFound&&manifest.HealthcheckPath!=""{
  interval:=manifest.HealthcheckInterval;if interval<=0{interval=30*time.Second}
  go m.monitorSiteHealth(siteID,pid,startToken,port,manifest.HealthcheckPath,interval)
 }
	return pid, nil
}

// ============================================================
// STOP
// ============================================================

// StopSite останавливает сайт (SIGTERM, потом SIGKILL).
func (m *ProcessManager) StopSite(siteID string) error {
	m.operationMu.Lock()
	defer m.operationMu.Unlock()
	return m.stopSiteLocked(siteID)
}

func (m *ProcessManager) stopSiteLocked(siteID string) error {
	if !validSiteID(siteID) { return fmt.Errorf("invalid site id") }
	if m.registryErr != nil || m.registry == nil { return fmt.Errorf("process registry unavailable: %v", m.registryErr) }
	record, exists := m.registry.Get(siteID)
	if !exists {
		_ = m.closeDeploymentProxy(siteID)
		return fmt.Errorf("site %s is not running", siteID)
	}
	if !verifyProcessRecord(record) {
		_ = m.registry.Delete(siteID)
		m.mu.Lock(); delete(m.procs,siteID); m.mu.Unlock()
		_ = m.closeDeploymentProxy(siteID)
		return fmt.Errorf("site %s process identity is stale; refusing to signal PID",siteID)
	}
	m.restartMu.Lock(); m.intentionalStops[siteID] = true; m.restartMu.Unlock()
	if err := killProcessGroup(record.PID, record.ProcessGroup); err != nil { m.restartMu.Lock(); delete(m.intentionalStops, siteID); m.restartMu.Unlock(); return err }
	proxyErr := m.closeDeploymentProxy(siteID)
	m.mu.Lock()
	delete(m.procs, siteID)
	m.mu.Unlock()
	err := m.registry.Delete(siteID)
	m.restartMu.Lock(); delete(m.intentionalStops, siteID); delete(m.restartAttempts, siteID); m.restartMu.Unlock()
	if err != nil { return err }
	return proxyErr
}

// ============================================================
// LOGS
// ============================================================

// GetLogs возвращает последние N строк лога сайта.
func (m *ProcessManager) GetLogs(siteID string, lines int) (string, error) {
 return readSiteLogs(m.DataRoot, siteID, lines)
}

// ============================================================
// УТИЛИТЫ
// ============================================================

// isAlive проверяет, жив ли процесс.
func isAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	// signal 0 = "проверка живости"
	proc, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	return proc.Signal(syscall.Signal(0)) == nil
}

// killProcess убивает процесс (SIGTERM, потом SIGKILL через 2 сек).
func killProcess(pid int) error {
	if !isAlive(pid) {
		return fmt.Errorf("process %d is not running", pid)
	}

	proc, err := os.FindProcess(pid)
	if err != nil {
		return fmt.Errorf("find process: %w", err)
	}

	// Сначала SIGTERM (вежливо).
	if err := proc.Signal(syscall.SIGTERM); err != nil {
		return fmt.Errorf("signal SIGTERM: %w", err)
	}

	// Ждём 2 секунды.
	time.Sleep(2 * time.Second)

	// Если всё ещё жив — SIGKILL.
	if isAlive(pid) {
		if err := proc.Signal(syscall.SIGKILL); err != nil {
			return fmt.Errorf("signal SIGKILL: %w", err)
		}
	}

	return nil
}

// findPIDBySite ищет PID процесса по сайту через pgrep.
// Используется, если агент перезапускался и не знает свой PID.
//
// Ищет процессы, у которых в командной строке есть "sites/<siteID>"
// или "php -S 0.0.0.0:<port>".
func findPIDBySite(dataRoot, siteID string) int {
	if !validSiteID(siteID) { return 0 }
	// Ищем php -S, который был запущен из папки этого сайта.
	pattern := filepath.Join(dataRoot, "sites", siteID)
	cmd := exec.Command("pgrep", "-f", pattern)
	out, err := runCommandOutputWithFallback(context.Background(), cmd)
	if err != nil {
		return 0
	}

	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if pid, err := strconv.Atoi(line); err == nil && pid > 0 {
			return pid
		}
	}
	return 0
}

// ============================================================
// ОБЩИЕ МЕТОДЫ
// ============================================================

// ListRunning возвращает список запущенных сайтов.
func (m *ProcessManager) ListRunning() []*Process {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]*Process, 0, len(m.procs))
	for _, p := range m.procs { if isAlive(p.PID) { out=append(out,p) } }
	return out
}

// Get возвращает процесс по siteID.
func (m *ProcessManager) Get(siteID string) (*Process, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	p, ok := m.procs[siteID]
	return p, ok
}

// StopAll останавливает все процессы (при выключении агента).
func (m *ProcessManager) StopAll() {
	if m.registry == nil {
		return
	}
	for _, record := range m.registry.List() {
		_ = m.StopSite(record.SiteID)
	}
}
// procAttr возвращает SysProcAttr для отвязки процесса.
func procAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setpgid: true}
}

// parsePID парсит строку в int.
func parsePID(s string) (int, error) {
	return strconv.Atoi(strings.TrimSpace(s))
}
// RestartSite restarts a site without pulling source changes.
func (m *ProcessManager) RestartSite(siteID, path string, port int, runtime string) (int, error) {
	return m.RestartSiteWithEnv(siteID, path, port, runtime, nil)
}

func (m *ProcessManager) RestartSiteWithEnv(siteID, path string, port int, runtime string, extraEnv map[string]string) (int, error) {
	m.operationMu.Lock()
	defer m.operationMu.Unlock()
	var previous ProcessRecord
	hadPrevious := false
	if m.registry != nil { previous, hadPrevious = m.registry.Get(siteID) }
	if err := m.stopSiteLocked(siteID); err != nil && !strings.Contains(err.Error(), "is not running") { return 0, err }
	startCommand := ""; if hadPrevious { startCommand = previous.StartCommand }
	if hadPrevious && previous.BackendPort > 0 {
		pid, err := m.startSiteWithCommandLocked(siteID, path, previous.BackendPort, runtime, extraEnv, startCommand)
		if err != nil { return 0, err }
		record, ok := m.registry.Get(siteID)
		if !ok { return 0, fmt.Errorf("restarted process record is missing") }
		record.Port = previous.Port
		record.BackendPort = previous.BackendPort
		if err := m.registry.Save(record); err != nil { return 0, fmt.Errorf("persist restarted backend identity: %w", err) }
		m.mu.Lock()
		if process := m.procs[siteID]; process != nil && process.PID == pid { process.Port = record.Port }
		m.mu.Unlock()
		if err := m.ensureDeploymentProxy(siteID, record.Port, record.BackendPort); err != nil {
			_ = m.stopSiteLocked(siteID)
			return 0, fmt.Errorf("restore stable listener after restart: %w", err)
		}
		return pid, nil
	}
	return m.startSiteWithCommandLocked(siteID, path, port, runtime, extraEnv, startCommand)
}

// DeploySite pulls the fast-forwardable Git revision, optionally rebuilds Go,
// then performs a stop/start cycle. Git conflicts and build errors are returned.
func (m *ProcessManager) DeploySite(siteID, path string, port int, runtime string, rebuild bool) (int, string, error) {
	m.operationMu.Lock()
	defer m.operationMu.Unlock()
	if !validSiteID(siteID) { return 0, "", fmt.Errorf("invalid site id") }
	if filepath.Clean(path) != filepath.Join("sites", siteID) || filepath.IsAbs(path) {
		return 0, "", fmt.Errorf("site path must be sites/<site_id>")
	}
	absPath, err := safeSiteDirectory(m.DataRoot, siteID)
	if err != nil { return 0, "", err }
	if _, err := os.Stat(absPath); err != nil { return 0, "", fmt.Errorf("site directory not found: %w", err) }
	out, err := runGitPull(absPath)
	if err != nil { return 0, out, err }
	if rebuild && runtime == "go" {
		cmd := exec.Command("go", "build", "-o", "site", ".")
		cmd.Dir = absPath
		buildOut, buildErr := runCommandCombinedOutputWithFallback(context.Background(), cmd)
		out += string(buildOut)
		if buildErr != nil { return 0, out, fmt.Errorf("go build: %w", buildErr) }
	}
	if stopErr := m.stopSiteLocked(siteID); stopErr != nil && !strings.Contains(stopErr.Error(), "is not running") { return 0, out, stopErr }
	pid, startErr := m.startSiteWithEnvLocked(siteID, path, port, runtime, nil)
	return pid, out, startErr
}

// GitPullSite serializes legacy in-place updates with deployments and lifecycle changes.
func (m *ProcessManager) GitPullSite(siteID string) (string, error) {
	m.operationMu.Lock()
	defer m.operationMu.Unlock()
	if !validSiteID(siteID) { return "", fmt.Errorf("invalid site id") }
	root, err := safeSiteDirectory(m.DataRoot, siteID)
	if err != nil { return "", err }
	return runGitPull(root)
}

// runGitPull выполняет git pull в папке сайта и возвращает вывод.
func runGitPull(path string) (string, error) {
	// Проверяем, что это git-репозиторий.
	if _, err := os.Stat(filepath.Join(path, ".git")); err != nil {
		return "", fmt.Errorf("not a git repository: %s", path)
	}

	out, err := runGitCommand(context.Background(), path, os.Environ(), "pull", "--ff-only")
	if err != nil {
		return string(out), fmt.Errorf("git pull: %w", err)
	}

	return string(out), nil
}


// validDeployBranch rejects option-like and path-traversal branch names before invoking Git.
func validGitCommit(commit string) bool {
	if len(commit) != 40 && len(commit) != 64 { return false }
	for _, r := range commit { if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f')) { return false } }
	return true
}

func validDeployBranch(branch string) bool {
	if branch == "" || len(branch) > 128 || strings.HasPrefix(branch, "-") ||
		strings.Contains(branch, "..") || strings.Contains(branch, "//") ||
		strings.Contains(branch, "@{") || strings.HasSuffix(branch, "/") ||
		strings.HasSuffix(branch, ".") {
		return false
	}
	for _, r := range branch {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9') || strings.ContainsRune("._/-", r)) {
			return false
		}
	}
	return true
}

func validDeployRepository(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || strings.ContainsAny(raw, "\r\n\x00") {
		return false
	}
	if u.Scheme == "https" {
		return u.User == nil
	}
	if u.Scheme == "ssh" {
		if u.User == nil { return true }
		_, hasPassword := u.User.Password()
		return u.User.Username() == "git" && !hasPassword
	}
	return false
}

func configuredDeploymentTimeout(seconds int, fallback time.Duration, minimum, maximum int, name string) (time.Duration, error) {
	if seconds == 0 { return fallback, nil }
	if seconds < minimum || seconds > maximum {
		return 0, fmt.Errorf("%s timeout must be between %d and %d seconds", name, minimum, maximum)
	}
	return time.Duration(seconds) * time.Second, nil
}

func truncateDeployOutput(value string) string {
	const max = 64 << 10
	if len(value) <= max { return value }
	return value[:max] + "\n[output truncated]"
}

// DeployGitSite builds an immutable release directory before touching the
// currently running application. A failed candidate start restores the prior
// process from its recorded working directory.
// gitCommandContext runs Git through Termux's POSIX shell. On Android, direct
// Go execve of Termux package binaries can fail with EACCES even though the
// same binary works from an interactive Termux shell. Keeping arguments as
// positional parameters avoids shell interpolation and preserves cancellation.
func gitCommandContext(ctx context.Context, args ...string) *exec.Cmd {
	shell := "sh"
	if prefix := os.Getenv("PREFIX"); prefix != "" {
		candidate := filepath.Join(prefix, "bin", "sh")
		if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() {
			shell = candidate
		}
	}
	commandArgs := []string{"-c", "exec \"$@\"", "yevqo-git", "git"}
	commandArgs = append(commandArgs, args...)
	return exec.CommandContext(ctx, shell, commandArgs...)
}

func gitCommand(args ...string) *exec.Cmd {
	return gitCommandContext(context.Background(), args...)
}

// runGitCommand executes Git through the Termux shell. Some Android app/service
// contexts reject execve of the Termux shell with EACCES even though the same
// shell is executable interactively. Only in that case, retry through Android's
// system shell; the inherited Termux environment (including termux-exec's
// LD_PRELOAD) is preserved so the system shell can resolve Termux's Git binary.
func runGitCommand(ctx context.Context, dir string, env []string, args ...string) ([]byte, error) {
	primary := "sh"
	if prefix := os.Getenv("PREFIX"); prefix != "" {
		candidate := filepath.Join(prefix, "bin", "sh")
		if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() {
			primary = candidate
		}
	}
	return runGitCommandWithShell(ctx, dir, env, primary, "/system/bin/sh", args...)
}

func runGitCommandWithShell(ctx context.Context, dir string, env []string, primaryShell, fallbackShell string, args ...string) ([]byte, error) {
	commandArgs := []string{"-c", "exec \"$@\"", "yevqo-git", "git"}
	commandArgs = append(commandArgs, args...)
	run := func(shell string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, shell, commandArgs...)
		if dir != "" {
			cmd.Dir = dir
		}
		if env != nil {
			cmd.Env = env
		}
		return cmd.CombinedOutput()
	}

	output, err := run(primaryShell)
	// EACCES can occur either while Go starts the Termux shell or later when
	// that shell execs the Git binary. In the latter case POSIX shells report
	// status 126, so checking only syscall.EACCES misses the original Android
	// "fork/exec .../git: permission denied" failure.
	if err == nil || (!errors.Is(err, syscall.EACCES) && !isGitShellPermissionDenied(err, output)) || fallbackShell == "" || fallbackShell == primaryShell {
		return output, err
	}
	if _, statErr := os.Stat(fallbackShell); statErr != nil {
		return output, fmt.Errorf("Termux shell %s could not start: %w (Android fallback shell %s unavailable: %v)", primaryShell, err, fallbackShell, statErr)
	}
	fallbackOutput, fallbackErr := run(fallbackShell)
	if fallbackErr != nil {
		combined := append(output, fallbackOutput...)
		return combined, fmt.Errorf("Termux shell %s could not start: %v; Android fallback shell failed: %w", primaryShell, err, fallbackErr)
	}
	return fallbackOutput, nil
}


func isShellExecPermissionDenied(err error, output []byte) bool {
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 126 {
		return false
	}
	diagnostic := strings.ToLower(string(output) + string(exitErr.Stderr))
	return strings.Contains(diagnostic, "permission denied") ||
		strings.Contains(diagnostic, "not executable") ||
		strings.Contains(diagnostic, "cannot execute")
}

func isGitShellPermissionDenied(err error, output []byte) bool {
	return isShellExecPermissionDenied(err, output)
}

// gitRepositoryCommand marks only the generated staging repository as safe.
 // Android shared storage (/sdcard) can report ownership differently from the
 // Termux process, causing Git's dubious-ownership guard to reject a repository
 // just cloned by this Agent.
 func gitRepositoryCommand(ctx context.Context, repositoryDir string, args ...string) *exec.Cmd {
 	safeDir, err := filepath.Abs(repositoryDir)
 	if err != nil {
 		safeDir = repositoryDir
 	}
 	gitArgs := []string{"-c", "safe.directory=" + safeDir, "-C", repositoryDir}
 	gitArgs = append(gitArgs, args...)
 	return gitCommandContext(ctx, gitArgs...)
 }

func (m *ProcessManager) DeployGitSite(req shared.SiteAction, rebuild bool) (int, string, string, string, error) {
	return m.DeployGitSiteWithJob(context.Background(), "", req, rebuild)
}

func (m *ProcessManager) DeployGitSiteWithJob(ctx context.Context, jobID string, req shared.SiteAction, rebuild bool) (int, string, string, string, error) {
	if ctx == nil { ctx = context.Background() }
	m.operationMu.Lock()
	defer m.operationMu.Unlock()

	if !validSiteID(req.SiteId) { return 0, "", "", "", fmt.Errorf("invalid site id") }
	m.UpdateDeploymentJob(req.SiteId, jobID, "preparing", 5, "Preparing deployment workspace")
	if err := ctx.Err(); err != nil { return 0, "", "", "", err }
	if !req.AllowProjectCode { return 0, "", "", "", fmt.Errorf("deployment blocked: explicit allow_project_code=true consent is required") }
	if !validDeployRepository(req.GitURL) { return 0, "", "", "", fmt.Errorf("Git repository must be an HTTPS or SSH URL without embedded credentials") }
	branch := req.GitBranch
	if branch == "" { branch = "main" }
	if !validDeployBranch(branch) { return 0, "", "", "", fmt.Errorf("invalid Git branch") }
	if !validHealthCheckPath(req.HealthCheckPath) { return 0, "", "", "", fmt.Errorf("invalid HTTP health check path") }
	cloneTimeout, err := configuredDeploymentTimeout(req.CloneTimeoutSeconds, 10*time.Minute, 30, 1800, "clone")
	if err != nil { return 0, "", "", "", err }
	buildTimeout, err := configuredDeploymentTimeout(req.BuildTimeoutSeconds, 20*time.Minute, 60, 7200, "build")
	if err != nil { return 0, "", "", "", err }
	healthTimeout, err := configuredDeploymentTimeout(req.HealthCheckTimeoutSeconds, 15*time.Second, 3, 300, "health check")
	if err != nil { return 0, "", "", "", err }
	if req.GitCommit != "" && !validGitCommit(req.GitCommit) { return 0, "", "", "", fmt.Errorf("invalid Git commit target") }
	if req.Runtime != "php" && req.Runtime != "go" && req.Runtime != "static" && req.Runtime != "nodejs" && req.Runtime != "custom" {
		return 0, "", "", "", fmt.Errorf("unsupported runtime %q; use a built-in runtime or custom with an explicit start command", req.Runtime)
	}
	

	siteRoot, err := safeSiteDirectory(m.DataRoot, req.SiteId)
	if err != nil { return 0, "", "", "", err }
	if err := os.MkdirAll(siteRoot, 0o750); err != nil { return 0, "", "", "", fmt.Errorf("create site directory: %w", err) }

	metadataRoot, err := ensureSafeSubdirectory(siteRoot, ".yevqo", 0o700)
	if err != nil { return 0, "", "", "", fmt.Errorf("prepare deployment metadata: %w", err) }
	stagingRoot, err := ensureSafeSubdirectory(metadataRoot, "staging", 0o700)
	if err != nil { return 0, "", "", "", fmt.Errorf("prepare deployment staging: %w", err) }
	releasesRoot, err := ensureSafeSubdirectory(metadataRoot, "releases", 0o700)
	if err != nil { return 0, "", "", "", fmt.Errorf("prepare release history: %w", err) }
	stageDir, err := os.MkdirTemp(stagingRoot, "deploy-*")
	if err != nil { return 0, "", "", "", fmt.Errorf("create deployment staging directory: %w", err) }
	defer os.RemoveAll(stageDir)

	gitEnv := append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	if req.GitToken != "" {
		if len(req.GitToken) > 512 || strings.ContainsAny(req.GitToken, "\r\n\x00") {
			return 0, "", "", "", fmt.Errorf("invalid Git credential")
		}
		encoded := base64.StdEncoding.EncodeToString([]byte("x-access-token:"+req.GitToken))
		gitEnv = append(gitEnv, "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=http.extraheader",
			"GIT_CONFIG_VALUE_0=AUTHORIZATION: basic "+encoded)
	}
	// Git transports can otherwise wait indefinitely on a stalled network or
	// an unresponsive SSH endpoint. Bound checkout time independently from the
	// longer build phase so a deployment cannot hold the engine forever.
	m.UpdateDeploymentJob(req.SiteId, jobID, "cloning", 15, "Cloning Git repository")
	cloneCtx, cancelClone := context.WithTimeout(ctx, cloneTimeout)
	defer cancelClone()
	cloneOutput, cloneErr := runGitCommand(cloneCtx, "", gitEnv, "clone", "--branch", branch, "--single-branch", "--depth", "1", req.GitURL, stageDir)
	output := strings.Builder{}
	output.Write(cloneOutput)
	if cloneErr != nil {
		if cloneCtx.Err() == context.DeadlineExceeded {
			return 0, truncateDeployOutput(output.String()), "", "", fmt.Errorf("Git checkout timed out after %s", cloneTimeout)
		}
		return 0, truncateDeployOutput(output.String()), "", "", fmt.Errorf("Git checkout failed: %w", cloneErr)
	}

	if req.GitCommit != "" {
		fetchOutput, fetchErr := runGitCommand(cloneCtx, stageDir, gitEnv, "-c", "safe.directory="+stageDir, "-C", stageDir, "fetch", "--depth", "1", "origin", req.GitCommit)
		output.Write(fetchOutput)
		if fetchErr != nil { return 0, truncateDeployOutput(output.String()), "", "", fmt.Errorf("fetch requested commit: %w", fetchErr) }
		checkoutOutput, checkoutErr := runGitCommand(cloneCtx, stageDir, gitEnv, "-c", "safe.directory="+stageDir, "-C", stageDir, "checkout", "--detach", "FETCH_HEAD")
		output.Write(checkoutOutput)
		if checkoutErr != nil { return 0, truncateDeployOutput(output.String()), "", "", fmt.Errorf("checkout requested commit: %w", checkoutErr) }
	}
	// Use the same credential/config environment as clone and capture stderr.
	// os/exec's Output() discarded Git's diagnostic, leaving only exit status 128
	// in the deployment UI and making repository/checkout failures impossible to
	// distinguish. Keep this command bounded by the checkout timeout as well.
	commitBytes, commitErr := runGitCommand(cloneCtx, stageDir, gitEnv, "-c", "safe.directory="+stageDir, "-C", stageDir, "rev-parse", "--verify", "HEAD^{commit}")
	if commitErr != nil {
		diagnostic := strings.TrimSpace(string(commitBytes))
		if len(diagnostic) > 500 { diagnostic = diagnostic[:500] }
		diagnostic = strings.ReplaceAll(diagnostic, req.GitURL, "[repository URL]")
		if diagnostic != "" {
			return 0, truncateDeployOutput(output.String()), "", "", fmt.Errorf("read checked-out commit: %w: %s", commitErr, diagnostic)
		}
		return 0, truncateDeployOutput(output.String()), "", "", fmt.Errorf("read checked-out commit: %w", commitErr)
	}
	commit := strings.TrimSpace(string(commitBytes))
	if len(commit) != 40 && len(commit) != 64 { return 0, truncateDeployOutput(output.String()), "", "", fmt.Errorf("Git returned an invalid commit identifier") }
	for _, r := range commit { if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f')) { return 0, truncateDeployOutput(output.String()), "", "", fmt.Errorf("Git returned an invalid commit identifier") } }
	dateBytes, err := runGitCommand(cloneCtx, stageDir, gitEnv, "-c", "safe.directory="+stageDir, "-C", stageDir, "show", "-s", "--format=%cI", "HEAD")
	if err != nil { return 0, truncateDeployOutput(output.String()), commit, "", fmt.Errorf("read commit date: %w", err) }
	commitDate := strings.TrimSpace(string(dateBytes))

	if err := ctx.Err(); err != nil { return 0, truncateDeployOutput(output.String()), "", "", err }
	rootDir := req.RootDir
	if rootDir == "" { rootDir = "." }
	if filepath.IsAbs(rootDir) || strings.Contains(rootDir, "\\") {
		return 0, truncateDeployOutput(output.String()), commit, commitDate, fmt.Errorf("invalid root directory")
	}
	rootDir = filepath.Clean(rootDir)
	if rootDir == ".." || strings.HasPrefix(rootDir, ".."+string(filepath.Separator)) {
		return 0, truncateDeployOutput(output.String()), commit, commitDate, fmt.Errorf("root directory must stay inside the site")
	}
	buildDir, err := safeAndroidBuildRoot(stageDir, rootDir)
	if err != nil { return 0, truncateDeployOutput(output.String()), commit, commitDate, fmt.Errorf("resolve deployment root: %w", err) }
	plan, err := AnalyzeProject(buildDir)
	if err != nil { return 0, truncateDeployOutput(output.String()), commit, commitDate, err }
 manifest,manifestFound,manifestErr:=readYevqoManifest(buildDir)
 if manifestErr!=nil{return 0,truncateDeployOutput(output.String()),commit,commitDate,manifestErr}
 if manifestFound{
  if manifest.Port>0&&int(req.Port)!=manifest.Port{return 0,truncateDeployOutput(output.String()),commit,commitDate,fmt.Errorf("deployment port %d does not match yevqo.yml run.port %d",req.Port,manifest.Port)}
  if req.HealthCheckPath==""{req.HealthCheckPath=manifest.HealthcheckPath}
  if req.StartCommand==""{req.StartCommand=manifest.Start}
  if manifest.Root!=""&&manifest.Root!="."{buildDir,err=safeAndroidBuildRoot(stageDir,filepath.Join(rootDir,manifest.Root));if err!=nil{return 0,truncateDeployOutput(output.String()),commit,commitDate,err};rootDir=filepath.Join(rootDir,manifest.Root)}
 }
 if req.Runtime=="custom"&&strings.TrimSpace(req.StartCommand)==""{return 0,truncateDeployOutput(output.String()),commit,commitDate,fmt.Errorf("custom runtime requires an explicit start command or run.command in yevqo.yml")}
	expectedStack := map[string]string{"php":"php", "go":"go", "static":"static", "nodejs":"nodejs"}[req.Runtime]
	if req.Runtime != "custom" && plan.Stack != expectedStack && !(req.Runtime == "php" && plan.Stack == "unknown") {
		return 0, truncateDeployOutput(output.String()), commit, commitDate, fmt.Errorf("detected stack %q does not match configured runtime %q", plan.Stack, req.Runtime)
	}
	if req.Runtime == "php" && plan.Stack == "unknown" {
		// Plain PHP sites without Composer have no dependency/build phase.
	} else {
		if m.BuildRunner == nil { m.BuildRunner = NewAndroidBuildRunner(m.DataRoot) }
		installCommand := plan.Install
		buildCommand := strings.TrimSpace(req.BuildCommand)
		if buildCommand == "" { buildCommand = plan.Build }
		if plan.Stack == "unknown" && buildCommand == "" && installCommand == "" {
			return 0, truncateDeployOutput(output.String()), commit, commitDate, fmt.Errorf("no build plan detected; configure install/build commands in yevqo.yml or use the Build Engine")
		}
		buildReq:=AndroidBuildRequest{
   SiteID:req.SiteId, SiteRoot:stageDir, RootDir:rootDir, Stack:plan.Stack,
   PackageTool:plan.PackageTool, InstallCommand:installCommand, BuildCommand:buildCommand,
   AllowProjectCode:true, Timeout:buildTimeout, MaxLogBytes:10<<20,
  }
  if manifestFound{buildReq.Environment=manifest.Environment;buildReq.ArtifactInclude=manifest.ArtifactsInclude;if len(buildReq.ArtifactInclude)==0&&manifest.Output!=""{buildReq.ArtifactInclude=[]string{filepath.ToSlash(filepath.Join(manifest.Output,"**"))}};buildReq.ArtifactExclude=manifest.ArtifactsExclude;buildReq.CacheEnabled=manifest.CacheEnabled;buildReq.CachePaths=manifest.CachePaths;buildReq.MinAvailableMemoryBytes=manifest.MemoryBytes}
  buildReq.OnStep=func(name string,index,total int){
   progress:=40;if total>0{progress+=index*25/total}
   state:="building";message:="Running build step: "+name
   if name=="install"{state="installing";message="Installing project dependencies"}
   m.UpdateDeploymentJob(req.SiteId,jobID,state,progress,message)
  }
  build:=m.BuildRunner.Run(ctx,buildReq)
		if historyErr := persistBuildHistory(m.DataRoot, req.SiteId, build); historyErr != nil {
			output.WriteString("Build history warning: " + historyErr.Error() + "\n")
		}
		output.WriteString("\n")
		output.WriteString(build.Output)
		if !build.Success {
			return 0, truncateDeployOutput(output.String()), commit, commitDate, fmt.Errorf("build failed: %s", build.Error)
		}
	}

	if req.StartCommand != "" {
		if _, commandErr := parseCustomStartCommand(buildDir, req.StartCommand); commandErr != nil {
			return 0, truncateDeployOutput(output.String()), commit, commitDate, commandErr
		}
	}
	if err := ctx.Err(); err != nil { return 0, truncateDeployOutput(output.String()), commit, commitDate, err }
	m.UpdateDeploymentJob(req.SiteId, jobID, "starting", 85, "Activating candidate release")
	releaseDir := filepath.Join(releasesRoot, commit)
	if _, statErr := os.Stat(releaseDir); statErr == nil {
		return 0, truncateDeployOutput(output.String()), commit, commitDate, fmt.Errorf("release %s already exists; refusing to overwrite it", commit)
	} else if !os.IsNotExist(statErr) {
		return 0, truncateDeployOutput(output.String()), commit, commitDate, statErr
	}
	if err := os.Rename(stageDir, releaseDir); err != nil {
		return 0, truncateDeployOutput(output.String()), commit, commitDate, fmt.Errorf("finalize immutable release: %w", err)
	}

	var previous ProcessRecord
	hadPrevious := false
	if m.registry != nil {
		previous, hadPrevious = m.registry.Get(req.SiteId)
	}
	if hadPrevious && !verifyProcessRecord(previous) {
		_ = m.registry.Delete(req.SiteId)
		m.mu.Lock()
		delete(m.procs, req.SiteId)
		m.mu.Unlock()
		hadPrevious = false
	}
	runPath := filepath.Join("sites", req.SiteId, ".yevqo", "releases", commit)
	if rootDir != "." { runPath = filepath.Join(runPath, rootDir) }
	tx := deploymentTransaction{Version:1, SiteID:req.SiteId, State:"activating", CandidateCommit:commit, HadPrevious:hadPrevious, Previous:previous}
	pid, startErr := m.activateBlueGreenRelease(ctx, tx, runPath, int(req.Port), req.Runtime, req.Env, req.StartCommand, req.HealthCheckPath, healthTimeout)
	if startErr != nil {
		return 0, truncateDeployOutput(output.String()), commit, commitDate, fmt.Errorf("release activation failed: %w", startErr)
	}
 if manifestFound&&manifest.DeployRestartSet{
  policy:="never";if manifest.DeployRestart{policy="always"}
  if policyErr:=m.setRestartPolicyLocked(req.SiteId,policy);policyErr!=nil{
   warning:=fmt.Sprintf("release %s is healthy, but restart policy could not be saved: %v",commit,policyErr)
   output.WriteString("\nWarning: "+warning)
   m.emitProcessLog(req.SiteId,warning)
  }
 }
	m.UpdateDeploymentJob(req.SiteId, jobID, "healthy", 100, "Release is healthy")
	output.WriteString(fmt.Sprintf("\nActivated release %s (pid %d)", commit, pid))
	return pid, truncateDeployOutput(output.String()), commit, commitDate, nil
}



func validReleaseCommit(commit string) bool {
	if len(commit) != 40 && len(commit) != 64 { return false }
	for _, r := range commit { if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f')) { return false } }
	return true
}

// ListSiteReleases reads immutable release directories and marks the release
// currently referenced by the durable process registry.
func (m *ProcessManager) ListSiteReleases(siteID, runtime string) ([]shared.SiteRelease, error) {
	m.operationMu.Lock()
	defer m.operationMu.Unlock()
	if !validSiteID(siteID) { return nil, fmt.Errorf("invalid site id") }
	root, err := safeSiteDirectory(m.DataRoot, siteID)
	if err != nil { return nil, err }
	releasesRoot, err := safeExistingSubdirectory(root, filepath.Join(".yevqo", "releases"))
	if os.IsNotExist(err) { return []shared.SiteRelease{}, nil }
	if err != nil { return nil, fmt.Errorf("resolve release history: %w", err) }
	entries, err := os.ReadDir(releasesRoot)
	if err != nil { return nil, fmt.Errorf("read release history: %w", err) }
	activeCommit := ""
	if m.registry != nil {
		if record, ok := m.registry.Get(siteID); ok {
			prefix := filepath.Join("sites", siteID, ".yevqo", "releases") + string(filepath.Separator)
			rel := filepath.Clean(record.RunPath)
			if strings.HasPrefix(rel, prefix) {
				rest := strings.TrimPrefix(rel, prefix)
				activeCommit = strings.SplitN(rest, string(filepath.Separator), 2)[0]
			}
		}
	}
	out := make([]shared.SiteRelease, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() || !validReleaseCommit(entry.Name()) { continue }
		releaseDir := filepath.Join(releasesRoot, entry.Name())
		resolved, resolveErr := filepath.EvalSymlinks(releaseDir)
		if resolveErr != nil { continue }
		rel, relErr := filepath.Rel(releasesRoot, resolved)
		if relErr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) { continue }
		date := ""
		if dateBytes, gitErr := runGitCommand(context.Background(), resolved, os.Environ(), "-C", resolved, "show", "-s", "--format=%cI", "HEAD"); gitErr == nil {
			date = strings.TrimSpace(string(dateBytes))
		}
		out = append(out, shared.SiteRelease{Commit:entry.Name(), Date:date, Active:entry.Name()==activeCommit, Runtime:runtime})
	}
	sort.Slice(out, func(i,j int) bool {
		if out[i].Date == out[j].Date { return out[i].Commit > out[j].Commit }
		return out[i].Date > out[j].Date
	})
	if len(out) > 50 { out = out[:50] }
	return out, nil
}

// RollbackSiteRelease switches to an existing immutable release without
// rebuilding it. If activation fails, the previously running process is restored.
func (m *ProcessManager) RollbackSiteRelease(siteID, commit, rootDir, runtime string, port int, startCommand string, extraEnv map[string]string) (int, error) {
	m.operationMu.Lock()
	defer m.operationMu.Unlock()
	if !validSiteID(siteID) { return 0, fmt.Errorf("invalid site id") }
	if !validReleaseCommit(commit) { return 0, fmt.Errorf("invalid release commit") }
	if runtime != "php" && runtime != "go" && runtime != "static" && runtime != "nodejs" && !(runtime == "custom" && startCommand != "") { return 0, fmt.Errorf("unsupported runtime: %s (custom runtime requires a start command)", runtime) }
	if port < 1024 || port > 65535 { return 0, fmt.Errorf("invalid site port") }
	if rootDir == "" { rootDir = "." }
	if filepath.IsAbs(rootDir) || strings.Contains(rootDir, "\\") { return 0, fmt.Errorf("invalid release root directory") }
	rootDir = filepath.Clean(rootDir)
	if rootDir == ".." || strings.HasPrefix(rootDir, ".."+string(filepath.Separator)) { return 0, fmt.Errorf("release root directory escapes site") }
	siteRoot, err := safeSiteDirectory(m.DataRoot, siteID)
	if err != nil { return 0, err }
	releasesRoot, err := safeExistingSubdirectory(siteRoot, filepath.Join(".yevqo", "releases"))
	if err != nil { return 0, fmt.Errorf("release history not found: %w", err) }
	resolvedReleasesRoot, err := filepath.EvalSymlinks(releasesRoot)
	if err != nil { return 0, fmt.Errorf("resolve release history: %w", err) }
	releaseDir := filepath.Join(releasesRoot, commit)
	releaseInfoOnDisk, err := os.Lstat(releaseDir)
	if err != nil { return 0, fmt.Errorf("release not found: %s", commit) }
	if !releaseInfoOnDisk.IsDir() || releaseInfoOnDisk.Mode()&os.ModeSymlink != 0 {
		return 0, fmt.Errorf("release must be a real directory")
	}
	resolvedRelease, err := filepath.EvalSymlinks(releaseDir)
	if err != nil { return 0, fmt.Errorf("resolve release %s: %w", commit, err) }
	releaseRel, err := filepath.Rel(resolvedReleasesRoot, resolvedRelease)
	if err != nil || releaseRel == "." || releaseRel == ".." || strings.HasPrefix(releaseRel, ".."+string(filepath.Separator)) {
		return 0, fmt.Errorf("release path resolves outside release history")
	}
	releaseInfo, err := os.Stat(resolvedRelease)
	if err != nil || !releaseInfo.IsDir() { return 0, fmt.Errorf("release is not a directory") }
	resolvedRoot, err := filepath.EvalSymlinks(filepath.Join(resolvedRelease, rootDir))
	if err != nil { return 0, fmt.Errorf("release root directory not found: %w", err) }
	if startCommand != "" { if _, commandErr := parseCustomStartCommand(resolvedRoot, startCommand); commandErr != nil { return 0, commandErr } }
	rel, err := filepath.Rel(resolvedRelease, resolvedRoot)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) { return 0, fmt.Errorf("release root resolves outside release directory") }
	if m.registry == nil || m.registryErr != nil { return 0, fmt.Errorf("process registry unavailable: %v", m.registryErr) }
	previous, hadPrevious := m.registry.Get(siteID)
	if hadPrevious && !verifyProcessRecord(previous) {
		_ = m.registry.Delete(siteID)
		m.mu.Lock()
		delete(m.procs, siteID)
		m.mu.Unlock()
		hadPrevious = false
	}
	runPath := filepath.Join("sites", siteID, ".yevqo", "releases", commit)
	if rootDir != "." { runPath = filepath.Join(runPath, rootDir) }
	tx := deploymentTransaction{Version:1, SiteID:siteID, State:"activating", CandidateCommit:commit, HadPrevious:hadPrevious, Previous:previous}
	pid, startErr := m.activateBlueGreenRelease(context.Background(), tx, runPath, port, runtime, extraEnv, startCommand, "", 15*time.Second)
	if startErr != nil { return 0, fmt.Errorf("could not activate release %s: %w", commit, startErr) }
	return pid, nil
}

// BuildSite runs the Android-native local provider for a site. Project code is
// executed only when the caller explicitly sets AllowProjectCode.
func (m *ProcessManager) BuildSite(req AndroidBuildRequest) AndroidBuildResult {
	m.operationMu.Lock()
	defer m.operationMu.Unlock()
	if !validSiteID(req.SiteID) {
		return AndroidBuildResult{Provider: "android-local", Stack: req.Stack, Error: "invalid site id"}
	}
	siteRoot, err := safeSiteDirectory(m.DataRoot, req.SiteID)
	if err != nil {
		return AndroidBuildResult{Provider: "android-local", Stack: req.Stack, Error: err.Error()}
	}
	req.SiteRoot = siteRoot
 if manifest,found,manifestErr:=readYevqoManifest(siteRoot);manifestErr!=nil{return AndroidBuildResult{SiteID:req.SiteID,Provider:"android-local",Stack:req.Stack,Error:manifestErr.Error()}}else if found{
  projectRoot:=manifest.Root;if projectRoot==""{projectRoot="."}
  req.RootDir=projectRoot
  if req.InstallCommand==""{req.InstallCommand=manifest.Install}
  if req.BuildCommand==""{req.BuildCommand=manifest.Build}
  if req.Environment==nil{req.Environment=manifest.Environment}
  if manifest.MemoryBytes>0{req.MinAvailableMemoryBytes=manifest.MemoryBytes}
  req.ArtifactInclude=manifest.ArtifactsInclude
  if len(req.ArtifactInclude)==0&&manifest.Output!=""{req.ArtifactInclude=[]string{filepath.ToSlash(filepath.Join(manifest.Output,"**"))}}
  req.ArtifactExclude=manifest.ArtifactsExclude
  req.CacheEnabled=manifest.CacheEnabled
  req.CachePaths=manifest.CachePaths
 }
	if m.BuildRunner == nil {
		m.BuildRunner = NewAndroidBuildRunner(m.DataRoot)
	}
	result := m.BuildRunner.Run(context.Background(), req)
	if historyErr := persistBuildHistory(m.DataRoot, req.SiteID, result); historyErr != nil {
		result.HistoryWarning = historyErr.Error()
	}
	return result
}

func (m *ProcessManager) monitorSiteHealth(siteID string,pid int,token string,port int,path string,interval time.Duration){
 if interval<time.Second{interval=time.Second};ticker:=time.NewTicker(interval);defer ticker.Stop();failures:=0
 for range ticker.C{
  record,ok:=m.registry.Get(siteID);if !ok||record.PID!=pid||record.StartToken!=token||!verifyProcessRecord(record){return}
  if err:=waitForHTTP(port,path,2*time.Second);err!=nil{failures++}else{failures=0}
  if failures<3{continue}
  latest,ok:=m.registry.Get(siteID);if ok&&latest.PID==pid&&latest.StartToken==token&&verifyProcessRecord(latest){_ = killProcessGroup(latest.PID,latest.ProcessGroup)}
  return
 }
}
