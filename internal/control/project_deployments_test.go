package control

import (
	"strings"
	"testing"

	"veltrix/internal/shared"
)

func TestDeploymentStoredState(t *testing.T) {
	cases := map[string]string{
		"queued":"queued",
		"preparing":"preparing",
		"cloning":"cloning",
		"installing":"installing",
		"building":"building",
		"starting":"starting",
		"healthy":"succeeded",
		"failed":"failed",
		"cancelled":"cancelled",
		"unknown":"running",
	}
	for input, want := range cases {
		if got := deploymentStoredState(input); got != want {
			t.Errorf("deploymentStoredState(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestDeploymentTerminal(t *testing.T) {
	for _, state := range []string{"succeeded", "failed", "cancelled"} {
		if !deploymentTerminal(state) { t.Errorf("%q should be terminal", state) }
	}
	for _, state := range []string{"queued", "preparing", "building", "starting", "running"} {
		if deploymentTerminal(state) { t.Errorf("%q should not be terminal", state) }
	}
}

func TestPublicYevqoBaseURL(t *testing.T) {
	t.Setenv("YEVQO_PUBLIC_URL", "https://panel.example.test/")
	got, ok := publicYevqoBaseURL()
	if !ok || got != "https://panel.example.test" { t.Fatalf("unexpected normalized URL: %q, %v", got, ok) }
	for _, value := range []string{"http://panel.example.test", "https://user:pass@panel.example.test", "https://panel.example.test/?x=1", "not-a-url"} {
		t.Setenv("YEVQO_PUBLIC_URL", value)
		if _, ok := publicYevqoBaseURL(); ok { t.Errorf("invalid public URL accepted: %q", value) }
	}
}

func TestValidateDeploymentConfirmation(t *testing.T) {
	const commit = "0123456789abcdef0123456789abcdef01234567"
	payload, err := shared.Marshal(&shared.StartSiteResult{Pid: 123, Port: 8080, CommitHash: commit})
	if err != nil { t.Fatal(err) }

	tests := []struct {
		name string
		result *shared.Result
		expectedCommit string
		expectedPort uint32
		wantErr string
	}{
		{name:"valid confirmation", result:&shared.Result{Ok:true,Payload:payload}, expectedCommit:commit, expectedPort:8080},
		{name:"missing result", expectedCommit:commit, expectedPort:8080, wantErr:"did not confirm"},
		{name:"failed result", result:&shared.Result{Ok:false}, expectedCommit:commit, expectedPort:8080, wantErr:"did not confirm"},
		{name:"missing payload", result:&shared.Result{Ok:true}, expectedCommit:commit, expectedPort:8080, wantErr:"invalid deployment response"},
		{name:"zero pid", result:func()*shared.Result{p,_:=shared.Marshal(&shared.StartSiteResult{Port:8080,CommitHash:commit});return &shared.Result{Ok:true,Payload:p}}(), expectedCommit:commit, expectedPort:8080, wantErr:"process identity"},
		{name:"wrong port", result:&shared.Result{Ok:true,Payload:payload}, expectedCommit:commit, expectedPort:8081, wantErr:"process identity"},
		{name:"invalid commit", result:func()*shared.Result{p,_:=shared.Marshal(&shared.StartSiteResult{Pid:123,Port:8080,CommitHash:"bad"});return &shared.Result{Ok:true,Payload:p}}(), expectedPort:8080, wantErr:"invalid deployed commit"},
		{name:"unexpected commit", result:&shared.Result{Ok:true,Payload:payload}, expectedCommit:"abcdefabcdefabcdefabcdefabcdefabcdefabcd", expectedPort:8080, wantErr:"instead of requested commit"},
	}
	for _, test := range tests {
		t.Run(test.name,func(t *testing.T){
			got,err:=validateDeploymentConfirmation(test.result,test.expectedCommit,test.expectedPort)
			if test.wantErr!="" {
				if err==nil||!strings.Contains(err.Error(),test.wantErr){t.Fatalf("expected error containing %q, got %#v (%v)",test.wantErr,got,err)}
				return
			}
			if err!=nil{t.Fatal(err)}
			if got.Pid!=123||got.Port!=8080||got.CommitHash!=commit{t.Fatalf("unexpected confirmation: %#v",got)}
		})
	}
}
