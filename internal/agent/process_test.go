package agent

import (
	"context"
	"os"
	"net"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strconv"
	"time"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"veltrix/internal/shared"
)


func TestStaticFileHandlerServesIndexFromConfiguredRoot(t *testing.T) {
	root := t.TempDir()
	want := "<h1>Yevqo static</h1>"
	if err := os.WriteFile(filepath.Join(root, "index.html"), []byte(want), 0o600); err != nil {
		t.Fatal(err)
	}
	handler, err := newStaticFileHandler(root)
	if err != nil {
		t.Fatalf("create static handler: %v", err)
	}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusOK)
	}
	if recorder.Body.String() != want {
		t.Fatalf("body = %q, want %q", recorder.Body.String(), want)
	}
}

func TestStaticFileHandlerRequiresDirectory(t *testing.T) {
	file := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := newStaticFileHandler(file); err == nil {
		t.Fatal("expected a non-directory document root to be rejected")
	}
}

func TestValidSiteID(t *testing.T) {
	for _, id := range []string{"blog", "my-site_2", "a"} {
		if !validSiteID(id) { t.Fatalf("expected %q to be valid", id) }
	}
	for _, id := range []string{"", "../escape", "a/b", "site name", strings.Repeat("a", 65)} {
		if validSiteID(id) { t.Fatalf("expected %q to be invalid", id) }
	}
}

func TestCreateSiteGeneratesRunnableGoStarter(t *testing.T) {
	root := t.TempDir()
	manager := NewProcessManager(root)
	if err := manager.CreateSite("go-demo", 8080, "go"); err != nil { t.Fatal(err) }
	for _, name := range []string{"go.mod", "main.go"} {
		if _, err := os.Stat(filepath.Join(root, "sites", "go-demo", name)); err != nil {
			t.Fatalf("Go starter file %s missing: %v", name, err)
		}
	}
	mainSource, err := os.ReadFile(filepath.Join(root, "sites", "go-demo", "main.go"))
	if err != nil { t.Fatal(err) }
	if !strings.Contains(string(mainSource), "http.ListenAndServe") || !strings.Contains(string(mainSource), "os.Getenv(\"PORT\")") {
		t.Fatalf("Go starter does not contain an HTTP server using PORT: %s", mainSource)
	}
}


func TestCustomRuntimeRequiresExplicitStartCommand(t *testing.T) {
 root:=t.TempDir()
 manager:=NewProcessManager(root)
 if err:=manager.CreateSite("custom-app",8124,"custom");err!=nil{t.Fatal(err)}
 _,err:=manager.StartSiteWithEnvAndCommand("custom-app",filepath.Join("sites","custom-app"),8124,"custom",nil,"")
 if err==nil||!strings.Contains(err.Error(),"custom runtime requires a start command") {
  t.Fatalf("expected custom runtime start command requirement, got %v",err)
 }
}

func TestCreateSiteIsNonDestructive(t *testing.T) {
	root := t.TempDir()
	manager := NewProcessManager(root)
	if err := manager.CreateSite("blog", 8000, "php"); err != nil { t.Fatal(err) }
	index := filepath.Join(root, "sites", "blog", "index.php")
	if _, err := os.Stat(index); err != nil { t.Fatalf("starter file missing: %v", err) }
	if err := os.WriteFile(index, []byte("keep me"), 0o600); err != nil { t.Fatal(err) }
	if err := manager.CreateSite("blog", 8000, "php"); err == nil { t.Fatal("expected existing site to be rejected") }
	got, err := os.ReadFile(index); if err != nil { t.Fatal(err) }
	if string(got) != "keep me" { t.Fatalf("existing site data was changed: %q", got) }
}

func TestSafeSiteDirectoryRejectsSymlinkEscape(t *testing.T) {
	root := t.TempDir()
	sites := filepath.Join(root, "sites")
	if err := os.MkdirAll(sites, 0o700); err != nil { t.Fatal(err) }
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(sites, "escape")); err != nil { t.Skipf("symlinks unavailable: %v", err) }
	if _, err := safeSiteDirectory(root, "escape"); err == nil { t.Fatal("expected symlink escape to be rejected") }
}


func TestValidDeployBranch(t *testing.T) {
	for _, branch := range []string{"main", "release/2026.11", "feature/new-site", "v1_2"} {
		if !validDeployBranch(branch) { t.Fatalf("expected branch %q to be valid", branch) }
	}
	for _, branch := range []string{"", "-option", "../main", "main..evil", "main//test", "main/", "main.", "branch name", "main\\test", "main@{1}"} {
		if validDeployBranch(branch) { t.Fatalf("expected branch %q to be rejected", branch) }
	}
}

func TestValidDeployRepository(t *testing.T) {
	for _, raw := range []string{"https://github.com/example/site.git", "ssh://git@github.com/example/site.git"} {
		if !validDeployRepository(raw) { t.Fatalf("expected repository URL %q to be valid", raw) }
	}
	for _, raw := range []string{"file:///tmp/site", "https://user:password@example.com/site.git", "https://example.com/site.git\n--upload-pack=evil", "git://example.com/site.git"} {
		if validDeployRepository(raw) { t.Fatalf("expected repository URL %q to be rejected", raw) }
	}
}

func TestTruncateDeployOutput(t *testing.T) {
	input := strings.Repeat("x", (64<<10)+10)
	got := truncateDeployOutput(input)
	if len(got) > (64<<10)+len("\n[output truncated]") { t.Fatalf("output was not bounded: %d bytes", len(got)) }
	if !strings.Contains(got, "[output truncated]") { t.Fatal("truncation marker missing") }
}


func TestDeployRequiresExplicitProjectCodeConsent(t *testing.T) {
	manager := &ProcessManager{}
	req := shared.SiteAction{SiteId: "demo", GitURL: "https://github.com/example/demo.git", Runtime: "static"}
	_, _, _, _, err := manager.DeployGitSite(req, false)
	if err == nil || !strings.Contains(err.Error(), "explicit allow_project_code=true consent") {
		t.Fatalf("expected explicit deployment consent error, got %v", err)
	}
}

func TestStartCommandFallsBackOnPermissionDenied(t *testing.T) {
	root := t.TempDir()
	binary := filepath.Join(root, "termux-php")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\nprintf '<%s>\\n' \"$@\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(binary, "-S", "127.0.0.1:8123", "-t", ".")
	cmd.Dir = root
	var output strings.Builder
	cmd.Stdout = &output
	cmd.Stderr = &output
	fallback, err := exec.LookPath("sh")
	if err != nil {
		t.Fatal(err)
	}
	attempts := 0
	started, err := startCommandWithFallbackUsing(cmd, fallback, func(candidate *exec.Cmd) error {
		attempts++
		if attempts == 1 { return syscall.EACCES }
		return candidate.Start()
	})
	if err != nil {
		t.Fatalf("expected fallback shell to start runtime: %v", err)
	}
	if err := started.Wait(); err != nil {
		t.Fatalf("fallback runtime exited with error: %v; output=%q", err, output.String())
	}
	for _, want := range []string{"<-S>", "<127.0.0.1:8123>", "<-t>", "<.>"} {
		if !strings.Contains(output.String(), want) {
			t.Fatalf("fallback did not preserve argument %q: %q", want, output.String())
		}
	}
}


func TestRunCommandOutputFallsBackAndPreservesArgv(t *testing.T) {
	root := t.TempDir()
	binary := filepath.Join(root, "termux-version")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\nprintf '<%s>\\n' \"$@\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	cmd := exec.CommandContext(ctx, binary, "1.2.3")
	// Simulate the direct-execution failure through an injected command runner.
	fallbackShell, err := exec.LookPath("sh")
	if err != nil { t.Fatal(err) }
	attempts := 0
	output, err := runCommandOutputWithFallbackUsing(ctx, cmd, fallbackShell, func(candidate *exec.Cmd) ([]byte, error) {
		attempts++
		if attempts == 1 { return nil, syscall.EACCES }
		return candidate.Output()
	})
	if err != nil { t.Fatalf("expected command output fallback to succeed: %v", err) }
	if attempts != 2 || strings.TrimSpace(string(output)) != "<1.2.3>" {
		t.Fatalf("unexpected fallback output/attempts: %d %q", attempts, output)
	}
}

func TestRunCommandCombinedOutputFallsBackAndPreservesArgv(t *testing.T) {
	root := t.TempDir()
	binary := filepath.Join(root, "termux-tool")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\nprintf '<%s>\\n' \"$@\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	shell, err := exec.LookPath("sh")
	if err != nil { t.Fatal(err) }
	ctx := context.Background()
	cmd := exec.CommandContext(ctx, binary, "--version", "argument")
	attempts := 0
	output, err := runCommandCombinedOutputWithFallbackUsing(ctx, cmd, shell, func(candidate *exec.Cmd) ([]byte, error) {
		attempts++
		if attempts == 1 { return nil, syscall.EACCES }
		return candidate.CombinedOutput()
	})
	if err != nil { t.Fatalf("expected command fallback to succeed: %v", err) }
	if attempts != 2 { t.Fatalf("expected direct attempt and fallback, got %d attempts", attempts) }
	for _, want := range []string{"<--version>", "<argument>"} {
		if !strings.Contains(string(output), want) { t.Fatalf("fallback lost argument %q: %q", want, output) }
	}
}

func TestRunTermuxPackageCommandFallsBackThroughBash(t *testing.T) {
	root := t.TempDir()
	pkg := filepath.Join(root, "pkg")
	script := "#!/usr/bin/env bash\nset -euo pipefail\nargs=(\"$@\")\n[[ \"${#args[@]}\" -eq 3 ]]\nprintf \"<%s>\\n\" \"${args[@]}\"\n"
	if err := os.WriteFile(pkg, []byte(script), 0o700); err != nil { t.Fatal(err) }
	bash, err := exec.LookPath("bash")
	if err != nil { t.Skipf("bash not installed in test environment: %v", err) }
	attempts := 0
	output, err := runTermuxPackageCommandUsing(context.Background(), pkg, []string{"install", "cloudflared", "-y"}, bash, func(cmd *exec.Cmd) ([]byte, error) {
		attempts++
		if attempts == 1 { return nil, syscall.EACCES }
		return cmd.CombinedOutput()
	})
	if err != nil { t.Fatalf("expected Bash package script fallback to succeed: %v", err) }
	if attempts != 2 { t.Fatalf("expected direct attempt and one fallback, got %d attempts", attempts) }
	for _, want := range []string{"<install>", "<cloudflared>", "<-y>"} {
		if !strings.Contains(string(output), want) { t.Fatalf("fallback lost argument %q: %q", want, output) }
	}
}

func TestNodeStartCommandUsesPackageManagerWithoutShell(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "package.json"), []byte("{\"scripts\":{\"start\":\"node server.js\"}}"), 0o600); err != nil { t.Fatal(err) }
	cmd, err := nodeStartCommand(root)
	if err != nil { t.Skipf("npm not installed in test environment: %v", err) }
	if cmd.Path == "" || len(cmd.Args) != 3 || cmd.Args[1] != "run" || cmd.Args[2] != "start" { t.Fatalf("unexpected Node start command: %#v", cmd.Args) }
	if strings.Contains(strings.ToLower(cmd.Path), "sh") { t.Fatalf("Node runtime must not invoke a shell: %s", cmd.Path) }
}

func TestCreateNodeSiteWritesStarterFiles(t *testing.T) {
	root := t.TempDir()
	manager := NewProcessManager(root)
	if err := manager.CreateSite("node-demo", 3000, "nodejs"); err != nil { t.Fatal(err) }
	for _, name := range []string{"package.json", "server.js"} {
		if _, err := os.Stat(filepath.Join(root, "sites", "node-demo", name)); err != nil { t.Fatalf("expected Node.js starter file %s: %v", name, err) }
	}
	if err := manager.CreateSite("invalid-node", 3000, "node"); err == nil { t.Fatal("expected unknown runtime to be rejected") }
}

func TestNodeRuntimeStartsServesAndStops(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil { t.Skip("Node.js is not installed") }
	if _, err := exec.LookPath("npm"); err != nil { t.Skip("npm is not installed") }
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil { t.Fatal(err) }
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()

	root := t.TempDir()
	manager := NewProcessManager(root)
	if err := manager.CreateSite("node-http", port, "nodejs"); err != nil { t.Fatal(err) }
	pid, err := manager.StartSite("node-http", filepath.Join("sites", "node-http"), port, "nodejs")
	if err != nil { t.Fatalf("start Node.js runtime: %v", err) }
	if pid <= 0 { t.Fatalf("invalid Node.js PID: %d", pid) }
	defer func() { _ = manager.StopSite("node-http") }()
	response, err := http.Get("http://127.0.0.1:" + strconv.Itoa(port))
	if err != nil { t.Fatalf("request Node.js site: %v", err) }
	_ = response.Body.Close()
	if response.StatusCode != http.StatusOK { t.Fatalf("unexpected HTTP status: %d", response.StatusCode) }
	if err := manager.StopSite("node-http"); err != nil { t.Fatalf("stop Node.js runtime: %v", err) }
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(port), 100*time.Millisecond)
		if err != nil { return }
		_ = conn.Close()
		time.Sleep(25*time.Millisecond)
	}
	t.Fatal("Node.js listener remained open after StopSite")
}

func TestListSiteReleasesMarksActiveRelease(t *testing.T) {
	root := t.TempDir()
	releasesRoot := filepath.Join(root, "sites", "demo", ".yevqo", "releases")
	if err := os.MkdirAll(releasesRoot, 0700); err != nil { t.Fatal(err) }
	releaseDir := filepath.Join(releasesRoot, strings.Repeat("a", 40))
	if err := os.MkdirAll(releaseDir, 0700); err != nil { t.Fatal(err) }
	manager := &ProcessManager{DataRoot:root}
	manager.registry, manager.registryErr = NewProcessRegistry(root)
	if err := manager.registry.Save(ProcessRecord{SiteID:"demo", PID:123, ProcessGroup:123, RunPath:filepath.Join("sites","demo",".yevqo","releases",strings.Repeat("a",40)), StartToken:"test"}); err != nil { t.Fatal(err) }
	releases, err := manager.ListSiteReleases("demo", "nodejs")
	if err != nil { t.Fatal(err) }
	if len(releases) != 1 || !releases[0].Active || releases[0].Runtime != "nodejs" { t.Fatalf("unexpected release history: %#v", releases) }
}

func TestValidReleaseCommit(t *testing.T) {
	for _, commit := range []string{strings.Repeat("a",40), strings.Repeat("f",64)} {
		if !validReleaseCommit(commit) { t.Fatalf("expected valid commit %q", commit) }
	}
	for _, commit := range []string{"", strings.Repeat("a",39), strings.Repeat("g",40), "../"+strings.Repeat("a",40)} {
		if validReleaseCommit(commit) { t.Fatalf("expected invalid commit %q", commit) }
	}
}

func TestRollbackRejectsReleaseSymlinkEscape(t *testing.T) {
	root:=t.TempDir()
	releases:=filepath.Join(root,"sites","demo",".yevqo","releases")
	if err:=os.MkdirAll(releases,0700);err!=nil{t.Fatal(err)}
	outside:=filepath.Join(root,"outside")
	if err:=os.MkdirAll(outside,0700);err!=nil{t.Fatal(err)}
	commit:=strings.Repeat("b",40)
	if err:=os.Symlink(outside,filepath.Join(releases,commit));err!=nil{t.Skipf("symlinks unavailable: %v",err)}
	manager:=&ProcessManager{DataRoot:root}
	if _, err := manager.RollbackSiteRelease("demo", commit, ".", "nodejs", 3000, "", nil); err == nil { t.Fatal("expected release symlink escape to be rejected") }
}

func TestSafeSiteDirectoryRejectsInternalSiteSymlink(t *testing.T) {
	root := t.TempDir()
	sites := filepath.Join(root, "sites")
	if err := os.MkdirAll(filepath.Join(sites, "real"), 0700); err != nil { t.Fatal(err) }
	if err := os.Symlink(filepath.Join(sites, "real"), filepath.Join(sites, "alias")); err != nil { t.Skipf("symlinks unavailable: %v", err) }
	if _, err := safeSiteDirectory(root, "alias"); err == nil {
		t.Fatal("expected internal site symlink to be rejected")
	}
}


func TestStartSiteRejectsOccupiedPort(t *testing.T) {
 listener, err := net.Listen("tcp", "127.0.0.1:0")
 if err != nil { t.Fatal(err) }
 defer listener.Close()
 port := listener.Addr().(*net.TCPAddr).Port
 root := t.TempDir()
 manager := NewProcessManager(root)
 if err := manager.CreateSite("occupied", port, "static"); err != nil { t.Fatal(err) }
 _, err = manager.StartSite("occupied", filepath.Join("sites", "occupied"), port, "static")
 if err == nil || !strings.Contains(err.Error(), "already in use") { t.Fatalf("expected occupied port error, got %v", err) }
}

func TestWaitForProcessExitEmitsCrashStatusWhenRestartDisabled(t *testing.T) {
 root := t.TempDir()
 registry, err := NewProcessRegistry(root)
 if err != nil { t.Fatal(err) }
 cmd := exec.Command("sh", "-c", "sleep 0.1; exit 1")
 cmd.SysProcAttr = procAttr()
 if err := cmd.Start(); err != nil { t.Fatal(err) }
 pid := cmd.Process.Pid
 token, err := processStartToken(pid)
 if err != nil { _ = cmd.Process.Kill(); _ = cmd.Wait(); t.Fatal(err) }
 record := ProcessRecord{SiteID:"crash", PID:pid, ProcessGroup:pid, Port:3000, Runtime:"static", WorkingDir:root, LogPath:filepath.Join(root,"crash.log"), StartedAt:time.Now(), StartToken:token, RestartPolicy:"never"}
 if err := registry.Save(record); err != nil { _ = cmd.Process.Kill(); _ = cmd.Wait(); t.Fatal(err) }
 var status string
 manager := &ProcessManager{DataRoot:root, registry:registry, procs:map[string]*Process{"crash":{SiteID:"crash",PID:pid}}, statusEmitter:func(_ string, value string, _ int){ status=value }}
 manager.waitForProcessExit("crash", pid, token, cmd)
 if status != "error" { t.Fatalf("crash status = %q, want error", status) }
 if _, ok := registry.Get("crash"); ok { t.Fatal("crashed process record was not removed") }
}

func TestKillProcessGroupStopsTermIgnoringDescendants(t *testing.T) {
 cmd := exec.Command("sh", "-c", "trap '' TERM; sleep 30")
 cmd.SysProcAttr = procAttr()
 if err := cmd.Start(); err != nil { t.Fatal(err) }
 pid := cmd.Process.Pid
 if err := killProcessGroup(pid, pid); err != nil { _ = cmd.Process.Kill(); _ = cmd.Wait(); t.Fatalf("kill process group: %v", err) }
 if processGroupAlive(pid) { t.Fatal("process group is still alive after forced shutdown") }
 _ = cmd.Wait()
}


func TestGitRepositoryCommandScopesSafeDirectory(t *testing.T) {
 repositoryDir := filepath.Join(t.TempDir(), "staging", "repo")
 cmd := gitRepositoryCommand(context.Background(), repositoryDir, "rev-parse", "--verify", "HEAD^{commit}")
 if len(cmd.Args) < 5 || (cmd.Args[0] != "sh" && !strings.HasSuffix(cmd.Args[0], "/bin/sh")) {
  t.Fatalf("Git must be launched through a POSIX shell: %#v", cmd.Args)
 }
 want := []string{"-c", `exec "$@"`, "yevqo-git", "git", "-c", "safe.directory=" + repositoryDir, "-C", repositoryDir, "rev-parse", "--verify", "HEAD^{commit}"}
 if len(cmd.Args) != len(want)+1 { t.Fatalf("git args = %#v, want shell plus %#v", cmd.Args, want) }
 for i := range want { if cmd.Args[i+1] != want[i] { t.Fatalf("git args = %#v, want shell plus %#v", cmd.Args, want) } }
}

func TestRunGitCommandFallsBackWhenTermuxShellCannotExecute(t *testing.T) {
	root := t.TempDir()
	primary := filepath.Join(root, "termux-sh")
	if err := os.WriteFile(primary, []byte("#!/bin/sh\nexit 99\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	binDir := filepath.Join(root, "bin")
	if err := os.MkdirAll(binDir, 0o700); err != nil {
		t.Fatal(err)
	}
	git := filepath.Join(binDir, "git")
	if err := os.WriteFile(git, []byte("#!/bin/sh\nprintf '<%s>\\n' \"$@\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	fallback, err := exec.LookPath("sh")
	if err != nil {
		t.Fatal(err)
	}
	env := []string{"PATH=" + binDir}
	output, err := runGitCommandWithShell(context.Background(), root, env, primary, fallback, "clone", "argument with spaces")
	if err != nil {
		t.Fatalf("expected fallback shell to run Git: %v (output %q)", err, output)
	}
	if got := string(output); !strings.Contains(got, "<clone>") || !strings.Contains(got, "<argument with spaces>") {
		t.Fatalf("fallback did not preserve Git arguments: %q", got)
	}
}

func TestGitCommandPreservesArgumentsWithoutShellInterpolation(t *testing.T) {
 args := []string{"clone", "https://example.test/a'b; touch /tmp/yevqo-pwned", "path with spaces"}
 cmd := gitCommandContext(context.Background(), args...)
 if len(cmd.Args) != len(args)+5 { t.Fatalf("unexpected Git command arguments: %#v", cmd.Args) }
 if cmd.Args[1] != "-c" || cmd.Args[2] != `exec "$@"` || cmd.Args[3] != "yevqo-git" || cmd.Args[4] != "git" {
  t.Fatalf("unexpected shell wrapper: %#v", cmd.Args)
 }
 for i, arg := range args {
  if cmd.Args[i+5] != arg { t.Fatalf("argument %d changed: got %q want %q", i, cmd.Args[i+5], arg) }
 }
}

func TestRunGitCommandFallsBackWhenGitExecReturnsPermissionStatus(t *testing.T) {
	root := t.TempDir()
	primary := filepath.Join(root, "termux-sh")
	fallback := filepath.Join(root, "android-sh")
	if err := os.WriteFile(primary, []byte("#!/bin/sh\necho Permission denied >&2\nexit 126\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fallback, []byte("#!/bin/sh\nprintf '<%s>\\n' \"$@\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}

	output, err := runGitCommandWithShell(context.Background(), root, []string{"PATH=/system/bin"}, primary, fallback, "clone", "https://example.test/repo")
	if err != nil {
		t.Fatalf("expected Android shell retry after Git exec status 126: %v (output %q)", err, output)
	}
	if got := string(output); !strings.Contains(got, "<clone>") || !strings.Contains(got, "<https://example.test/repo>") {
		t.Fatalf("fallback did not receive original Git arguments: %q", got)
	}
}

func TestRunCommandOutputFallsBackAfterShellExit126(t *testing.T) {
	root:=t.TempDir()
	binary:=filepath.Join(root,"termux-tool")
	if err:=os.WriteFile(binary,[]byte("#!/bin/sh\nprintf '<%s>\\n' \"$@\"\n"),0o700);err!=nil{t.Fatal(err)}
	shell,err:=exec.LookPath("sh");if err!=nil{t.Fatal(err)}
	cmd:=exec.CommandContext(context.Background(),binary,"--version")
	attempts:=0
	output,err:=runCommandOutputWithFallbackUsing(context.Background(),cmd,shell,func(candidate *exec.Cmd)([]byte,error){
		attempts++
		if attempts==1{permissionOutput,permissionErr:=exec.Command("sh","-c","echo Permission denied >&2; exit 126").CombinedOutput();return permissionOutput,permissionErr}
		return candidate.Output()
	})
	if err!=nil{t.Fatalf("expected fallback after shell exit 126: %v",err)}
	if attempts!=2||strings.TrimSpace(string(output))!="<--version>"{t.Fatalf("unexpected fallback result: attempts=%d output=%q",attempts,output)}
}

func TestRunTermuxPackageCommandFallsBackThroughBashAfterShellExit126(t *testing.T) {
	root:=t.TempDir()
	pkg:=filepath.Join(root,"pkg")
	script:="#!/usr/bin/env bash\nset -euo pipefail\nprintf '<%s>\\n' \"$@\"\n"
	if err:=os.WriteFile(pkg,[]byte(script),0o700);err!=nil{t.Fatal(err)}
	bash,err:=exec.LookPath("bash");if err!=nil{t.Skipf("bash not installed: %v",err)}
	attempts:=0
	output,err:=runTermuxPackageCommandUsing(context.Background(),pkg,[]string{"install","cloudflared","-y"},bash,func(candidate *exec.Cmd)([]byte,error){
		attempts++
		if attempts==1{permissionOutput,permissionErr:=exec.Command("sh","-c","echo Permission denied >&2; exit 126").CombinedOutput();return permissionOutput,permissionErr}
		return candidate.CombinedOutput()
	})
	if err!=nil{t.Fatalf("expected Bash fallback after shell exit 126: %v",err)}
	if attempts!=2{t.Fatalf("expected two command attempts, got %d",attempts)}
	for _,want:=range []string{"<install>","<cloudflared>","<-y>"}{if !strings.Contains(string(output),want){t.Fatalf("fallback lost %q: %q",want,output)}}
}

func TestShellExit126RequiresPermissionDiagnostic(t *testing.T) {
	plainErr:=exec.Command("sh","-c","exit 126").Run()
	if isShellExecPermissionDenied(plainErr,nil) { t.Fatal("ordinary exit 126 must not trigger a retry") }
	output,permissionErr:=exec.Command("sh","-c","echo Permission denied >&2; exit 126").CombinedOutput()
	if !isShellExecPermissionDenied(permissionErr,output) { t.Fatalf("permission-denied exit 126 was not recognized: %q (%v)",output,permissionErr) }
}
