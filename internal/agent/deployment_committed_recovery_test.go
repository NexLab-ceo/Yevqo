package agent

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCommittedDeploymentJournalIsCleanedOnAgentStartup(t *testing.T) {
	root := t.TempDir()
	siteRoot := filepath.Join(root, "sites", "demo")
	if err := os.MkdirAll(siteRoot, 0o700); err != nil {
		t.Fatal(err)
	}

	manager := NewProcessManager(root)
	tx := deploymentTransaction{
		Version: 1,
		SiteID:  "demo",
		State:   "committed",
		CandidateCommit: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
	}
	if err := manager.persistDeploymentTransaction(tx); err != nil {
		t.Fatalf("persist committed transaction: %v", err)
	}

	restarted := NewProcessManager(root)
	if _, exists, err := restarted.readDeploymentTransaction("demo"); err != nil {
		t.Fatalf("read transaction after recovery: %v", err)
	} else if exists {
		t.Fatal("committed deployment journal should be cleaned during startup recovery")
	}
}
