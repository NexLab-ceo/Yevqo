// Package agent — часть VELTRIX Dock, которая работает на телефонах пользователей.
// Этот файл: запуск/остановка Cloudflare Tunnel для сайтов.
package agent

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"net/http"
	"io"
	"strings"
	"sync"
	"syscall"
	"time"
)

// TunnelsDir — папка для конфигов cloudflared.
const tunnelsDir = "cloudflared"

// Tunnel — запущенный туннель для одного сайта.
type Tunnel struct {
	SiteID   string
	Hostname string
	PID      int
	Cmd      *exec.Cmd
	LogPath  string
}

// TunnelManager — менеджер туннелей.
type TunnelManager struct {
	DataRoot string
	mu       sync.RWMutex
	tunnels  map[string]*Tunnel // key = siteID
}

// cloudflaredRunArgs keeps tunnel-level flags before the run subcommand and
// run-only token flags after it, matching cloudflared's CLI grammar.
func cloudflaredRunArgs(tokenPath string) []string {
	return []string{"tunnel", "--no-autoupdate", "run", "--token-file", tokenPath}
}

// NewTunnelManager создаёт менеджер.
func NewTunnelManager(dataRoot string) *TunnelManager {
	return &TunnelManager{
		DataRoot: dataRoot,
		tunnels:  make(map[string]*Tunnel),
	}
}

// ============================================================
// START
// ============================================================

// StartTunnel запускает Cloudflare Tunnel для сайта.
//
// Параметры:
//   - siteID:        "blog"
//   - port:          локальный порт сайта (например, 8000)
//   - tunnelToken:   токен Cloudflare Tunnel (из панели Cloudflare)
//   - hostname:      публичный домен (например, "blog.user1.com")
func (m *TunnelManager) StartTunnel(siteID string, port int, tunnelToken, hostname string) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !validTunnelSiteID(siteID) { return 0, errors.New("invalid site id") }
	if port < 1024 || port > 65535 { return 0, errors.New("invalid site port") }
	if strings.TrimSpace(tunnelToken) == "" { return 0, errors.New("Cloudflare Tunnel token is required") }
	if strings.TrimSpace(hostname) == "" || strings.ContainsAny(hostname, "/\\\\ \r\n\t") { return 0, errors.New("invalid public hostname") }
	// Проверяем, что cloudflared установлен.
	binary, err := exec.LookPath("cloudflared")
	if err != nil {
		binary = filepath.Join(m.DataRoot, "bin", "cloudflared")
		if _, statErr := os.Stat(binary); statErr != nil {
			return 0, errors.New("cloudflared not found (install it first)")
		}
	}

	// Проверяем, что туннель ещё не запущен.
	if t, ok := m.tunnels[siteID]; ok && isAlive(t.PID) {
		return t.PID, fmt.Errorf("tunnel for %s is already running (pid %d)", siteID, t.PID)
	}
	for _, pid := range findTunnelPIDs(siteID) {
		if isAlive(pid) {
			return pid, fmt.Errorf("tunnel for %s is already running outside the current Agent process state (pid %d); stop it before creating another", siteID, pid)
		}
	}

	// Папка для конфигов cloudflared.
	cfgDir := filepath.Join(m.DataRoot, tunnelsDir)
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		return 0, fmt.Errorf("create cloudflared dir: %w", err)
	}

	// Лог-файл для туннеля.
	logDir := filepath.Join(m.DataRoot, "logs")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		return 0, fmt.Errorf("create logs dir: %w", err)
	}
	logPath := filepath.Join(logDir, siteID+"-tunnel.log")
	tokenPath := filepath.Join(cfgDir, siteID+".token")
	if err := os.WriteFile(tokenPath, []byte(strings.TrimSpace(tunnelToken)+"\n"), 0o600); err != nil { return 0, fmt.Errorf("store tunnel token: %w", err) }
	if err := os.Chmod(tokenPath, 0o600); err != nil {
		_ = os.Remove(tokenPath)
		return 0, fmt.Errorf("secure tunnel token: %w", err)
	}
	keepToken := false
	defer func() {
		if !keepToken {
			_ = os.Remove(tokenPath)
		}
	}()

	// Логи и токен доступны только пользователю Agent.
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return 0, fmt.Errorf("open tunnel log: %w", err)
	}

	// Capture the current end of the append-only log. Readiness must be based
	// exclusively on output from this process, never on a previous attempt.
	logInfo, err := logFile.Stat()
	if err != nil {
		logFile.Close()
		return 0, fmt.Errorf("stat tunnel log: %w", err)
	}
	logOffset := logInfo.Size()

	// Не передаём секрет в argv: его можно было увидеть через список процессов.
	// Для remotely-managed Tunnel Cloudflare хранит ingress-маршруты в Zero Trust.
	cmd := exec.Command(binary, cloudflaredRunArgs(tokenPath)...)
	cmd.Dir = m.DataRoot
	cmd.Stdout = logFile
	cmd.Stderr = logFile

	// Отвязываем от родителя.
	cmd.SysProcAttr = procAttr()

	// Запускаем.
	started, startErr := startCommandWithFallback(cmd, androidFallbackShell())
	if startErr != nil {
		_ = logFile.Close()
		_ = os.Remove(tokenPath)
		return 0, fmt.Errorf("start cloudflared: %w", startErr)
	}
	cmd = started

	// Родительский процесс закрывает свой дескриптор; дочерний сохраняет stdout/stderr.
	_ = logFile.Close()
	pid := cmd.Process.Pid
	_ = cmd.Process.Release()

	// Ждём подтверждения регистрации соединения на edge, а не просто живого PID.
	if err := waitForTunnelReady(pid, logPath, logOffset, 30*time.Second); err != nil {
		_ = killProcess(pid)
		return 0, fmt.Errorf("Cloudflare Tunnel did not become ready: %w (see %s)", err, logPath)
	}

	// Сохраняем.
	m.tunnels[siteID] = &Tunnel{
		SiteID:   siteID,
		Hostname: hostname,
		PID:      pid,
		Cmd:      cmd,
		LogPath:  logPath,
	}

	log.Printf("tunnel started for %s: %s -> localhost:%d (pid %d)",
		siteID, hostname, port, pid)

	keepToken = true
	return pid, nil
}


// validTunnelSiteID keeps site identifiers safe for token/log filenames and pgrep patterns.
func validTunnelSiteID(id string) bool {
 if id == "" || len(id) > 64 { return false }
 for _, r := range id { if !(r >= 'a' && r <= 'z') && !(r >= 'A' && r <= 'Z') && !(r >= '0' && r <= '9') && r != '-' && r != '_' { return false } }
 return true
}

// waitForTunnelReady requires cloudflared to report an edge connection registration.
func waitForTunnelReady(pid int, logPath string, offset int64, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	var recent []string
	for time.Now().Before(deadline) {
		if !isAlive(pid) {
			if len(recent) > 0 {
				return fmt.Errorf("cloudflared process exited before registering an edge connection; latest output: %s", strings.Join(recent, " | "))
			}
			return errors.New("cloudflared process exited before registering an edge connection")
		}
		file, err := os.Open(logPath)
		if err == nil {
			_, _ = file.Seek(offset, io.SeekStart)
			buffer := make([]byte, 16*1024)
			n, _ := file.Read(buffer)
			_ = file.Close()
			if n > 0 {
				offset += int64(n)
				for _, line := range strings.Split(string(buffer[:n]), "\n") {
					line = strings.TrimSpace(line)
					if line == "" { continue }
					line = redactTunnelLogLine(line)
					recent = append(recent, line)
					if len(recent) > 6 { recent = recent[len(recent)-6:] }
					lower := strings.ToLower(line)
					if strings.Contains(lower, "registered tunnel connection") ||
						strings.Contains(lower, "connection registered") {
						return nil
					}
					if strings.Contains(lower, "invalid tunnel token") ||
						strings.Contains(lower, "unauthorized") {
						return errors.New("Cloudflare rejected the tunnel credentials")
					}
				}
			}
		}
		time.Sleep(500 * time.Millisecond)
	}
	if len(recent) > 0 {
		return fmt.Errorf("timed out waiting for a registered tunnel connection; latest cloudflared output: %s", strings.Join(recent, " | "))
	}
	return errors.New("timed out waiting for a registered tunnel connection; cloudflared produced no new log output")
}

// redactTunnelLogLine removes common credential-bearing values before a log
// fragment is included in an Agent command error returned to the Control Plane.
func redactTunnelLogLine(line string) string {
	lower := strings.ToLower(line)
	for _, marker := range []string{"token=", "token:", "authorization:", "bearer "} {
		if i := strings.Index(lower, marker); i >= 0 {
			line = line[:i] + marker + "[REDACTED]"
			lower = strings.ToLower(line)
		}
	}
	if len(line) > 500 { line = line[:500] }
	return line
}

// ============================================================
// STOP
// ============================================================

// StopTunnel останавливает туннель сайта.
func (m *TunnelManager) StopTunnel(siteID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !validTunnelSiteID(siteID) { return errors.New("invalid site id") }
	if t, ok := m.tunnels[siteID]; ok && isAlive(t.PID) {
		if err := killProcess(t.PID); err != nil { return err }
	}
	// Agent restarts can leave detached connectors outside the in-memory map.
	// Stop every matching PID so older duplicate processes cannot keep running.
	for _, pid := range findTunnelPIDs(siteID) {
		if isAlive(pid) {
			if err := killProcess(pid); err != nil { return err }
		}
	}
	_ = os.Remove(filepath.Join(m.DataRoot, tunnelsDir, siteID+".token"))
	delete(m.tunnels, siteID)
	return nil
}

// ============================================================
// STATUS
// ============================================================

// IsRunning проверяет, запущен ли туннель для сайта.
func (m *TunnelManager) IsRunning(siteID string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	t, ok := m.tunnels[siteID]
	return ok && isAlive(t.PID)
}

// ListRunning — все активные туннели.
func (m *TunnelManager) ListRunning() []*Tunnel {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]*Tunnel, 0, len(m.tunnels))
	for _, t := range m.tunnels {
		if isAlive(t.PID) {
			out = append(out, t)
		}
	}
	return out
}

// ============================================================
// CONFIG (config.yml для нескольких сайтов через один туннель)
// ============================================================

// TunnelConfig — описание одного ingress-правила.
type TunnelConfig struct {
	Hostname string
	Service  string // "http://localhost:8000"
}

// WriteTunnelConfig пишет config.yml для cloudflared.
// Используется, если пользователь хочет один туннель для нескольких сайтов.
//
// Пример:
//
//	tunnel: <UUID>
//	credentials-file: /path/<UUID>.json
//	ingress:
//	  - hostname: blog.user1.com
//	    service: http://localhost:8000
//	  - hostname: shop.user1.com
//	    service: http://localhost:8001
//	  - service: http_status:404
func (m *TunnelManager) WriteTunnelConfig(tunnelUUID, credentialsPath string, rules []TunnelConfig) (string, error) {
	cfgDir := filepath.Join(m.DataRoot, tunnelsDir)
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		return "", fmt.Errorf("create dir: %w", err)
	}

	cfgPath := filepath.Join(cfgDir, "config.yml")

	var sb strings.Builder
	sb.WriteString("tunnel: " + tunnelUUID + "\n")
	sb.WriteString("credentials-file: " + credentialsPath + "\n")
	sb.WriteString("ingress:\n")
	for _, r := range rules {
		sb.WriteString("  - hostname: " + r.Hostname + "\n")
		sb.WriteString("    service: " + r.Service + "\n")
	}
	sb.WriteString("  - service: http_status:404\n")

	if err := os.WriteFile(cfgPath, []byte(sb.String()), 0o644); err != nil {
		return "", fmt.Errorf("write config: %w", err)
	}

	return cfgPath, nil
}

// ============================================================
// УТИЛИТЫ
// ============================================================

// findTunnelPID ищет PID cloudflared по siteID (если агент перезапускался).
func findTunnelPIDs(siteID string) []int {
	if !validTunnelSiteID(siteID) { return nil }
	cmd := exec.Command("pgrep", "-f", "cloudflared.*"+siteID+"\\.token")
	out, err := runCommandOutputWithFallback(context.Background(), cmd)
	if err != nil { return nil }
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	pids := make([]int, 0, len(lines))
	seen := make(map[int]struct{}, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" { continue }
		pid, err := parsePID(line)
		if err != nil || pid <= 0 { continue }
		if _, ok := seen[pid]; ok { continue }
		seen[pid] = struct{}{}
		pids = append(pids, pid)
	}
	return pids
}

// CheckCloudflared проверяет, установлен ли cloudflared.
func CheckCloudflared() (bool, string) {
	cmd := exec.Command("cloudflared", "--version")
	started, err := startCommandWithFallback(cmd, androidFallbackShell())
	if err != nil {
		return false, "cloudflared not found or cannot be executed (install it first)"
	}
	if err := started.Wait(); err != nil {
		return false, "cloudflared is installed but could not run --version"
	}
	return true, "ok"
}


// runTermuxPackageCommand executes Termux's Bash-based pkg script. If Android
// denies direct script execution (EACCES), invoke the script explicitly with
// Bash. The script's Bash syntax and argument boundaries are preserved.
func runTermuxPackageCommand(ctx context.Context, pkg string, args ...string) ([]byte, error) {
	bash := ""
	if prefix := strings.TrimSpace(os.Getenv("PREFIX")); prefix != "" {
		candidate := filepath.Join(prefix, "bin", "bash")
		if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() {
			bash = candidate
		}
	}
	if bash == "" {
		bash, _ = exec.LookPath("bash")
	}
	return runTermuxPackageCommandUsing(ctx, pkg, args, bash, func(cmd *exec.Cmd) ([]byte, error) {
		return cmd.CombinedOutput()
	})
}

func runTermuxPackageCommandUsing(ctx context.Context, pkg string, args []string, fallbackBash string, run func(*exec.Cmd) ([]byte, error)) ([]byte, error) {
	output, err := run(exec.CommandContext(ctx, pkg, args...))
	if (!errors.Is(err, syscall.EACCES) && !isShellExecPermissionDenied(err, output)) || fallbackBash == "" {
		return output, err
	}
	fallbackArgs := append([]string{pkg}, args...)
	fallbackOutput, fallbackErr := run(exec.CommandContext(ctx, fallbackBash, fallbackArgs...))
	if fallbackErr != nil {
		return fallbackOutput, fmt.Errorf("direct pkg execution denied: %v; Bash fallback failed: %w", err, fallbackErr)
	}
	return fallbackOutput, nil
}

// InstallCloudflared downloads the official Linux release into the user's VELTRIX directory.
// Android/Termux runs without root; the binary is installed in DataRoot/bin.
func (m *TunnelManager) InstallCloudflared() (string, error) {
 // Termux maintains a native Android package; do not download a glibc Linux binary onto Android.
 if runtime.GOOS == "android" || strings.Contains(os.Getenv("PREFIX"), "com.termux") {
  pkg, err := exec.LookPath("pkg")
  if err != nil { return "", errors.New("Termux pkg command not found") }
  ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute); defer cancel()
  output, err := runTermuxPackageCommand(ctx, pkg, "install", "cloudflared", "-y")
  if err != nil { return "", fmt.Errorf("install cloudflared from Termux repository: %w: %s", err, strings.TrimSpace(string(output))) }
  binary, err := exec.LookPath("cloudflared")
  if err != nil { return "", errors.New("Termux package installed but cloudflared is not available in PATH") }
  return binary, nil
 }
 arch := runtime.GOARCH
 if arch != "arm64" && arch != "amd64" { return "", fmt.Errorf("unsupported architecture: %s", arch) }
 binDir := filepath.Join(m.DataRoot, "bin")
 if err := os.MkdirAll(binDir, 0o755); err != nil { return "", err }
 target := filepath.Join(binDir, "cloudflared")
 req, err := http.NewRequest(http.MethodGet, "https://github.com/cloudflare/cloudflared/releases/latest/download/cloudflared-linux-"+arch, nil)
 if err != nil { return "", err }
 ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute); defer cancel(); req=req.WithContext(ctx)
 resp, err := (&http.Client{Timeout:3*time.Minute}).Do(req); if err != nil { return "", fmt.Errorf("download cloudflared: %w",err) }; defer resp.Body.Close()
 if resp.StatusCode != http.StatusOK { return "", fmt.Errorf("Cloudflare download returned HTTP %d",resp.StatusCode) }
 tmp:=target+".tmp"; file,err:=os.OpenFile(tmp,os.O_CREATE|os.O_TRUNC|os.O_WRONLY,0o700);if err!=nil{return "",err}
 n,copyErr:=io.Copy(file,io.LimitReader(resp.Body,100<<20));closeErr:=file.Close()
 if copyErr!=nil{_ = os.Remove(tmp);return "",copyErr};if closeErr!=nil{_ = os.Remove(tmp);return "",closeErr}
 if n<1<<20{_ = os.Remove(tmp);return "",errors.New("downloaded cloudflared binary is unexpectedly small")}
 if err=os.Chmod(tmp,0o755);err!=nil{_ = os.Remove(tmp);return "",err}
 if err=os.Rename(tmp,target);err!=nil{_ = os.Remove(tmp);return "",err}
 return target,nil
}
