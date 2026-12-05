package trust

import (
 "strings"
 "testing"
 "time"
)

func testReleaseManifest(t *testing.T) (ReleaseManifest, []byte, time.Time) {
 t.Helper()
 pub, priv, err := GenerateKeyPair(); if err != nil { t.Fatal(err) }
 now := time.Date(2026,12,5,12,0,0,0,time.UTC)
 sum := strings.Repeat("a",64)
 manifest, err := SignReleaseManifest(ReleaseManifest{Product:"yevqo-agent",Version:"1.2.3",Filename:"yevqo_1.2.3_aarch64.deb",Architecture:"aarch64",SHA256:sum,Size:123456,PublishedAt:now},priv)
 if err != nil { t.Fatal(err) }
 return manifest,pub,now
}

func TestReleaseManifestCanonicalEncoding(t *testing.T) {
	manifest, _, _ := testReleaseManifest(t)
	want := "yevqo:agent-release:v1\nyevqo-agent\n1.2.3\nyevqo_1.2.3_aarch64.deb\naarch64\n" +
		strings.Repeat("a", 64) + "\n123456\n2026-12-05T12:00:00Z\n" + manifest.KeyID + "\n"
	if got := string(canonicalReleaseManifest(manifest)); got != want {
		t.Fatalf("canonical release bytes mismatch:\\n got: %q\\nwant: %q", got, want)
	}
}

func TestReleaseManifestRoundTrip(t *testing.T) {
 manifest,pub,_ := testReleaseManifest(t)
 if err := VerifyReleaseManifest(manifest,pub); err != nil { t.Fatalf("valid release rejected: %v",err) }
}

func TestReleaseManifestRejectsTampering(t *testing.T) {
 tests := []struct{name string; mutate func(*ReleaseManifest)}{
  {"version",func(m *ReleaseManifest){m.Version="1.2.4"}},
  {"filename",func(m *ReleaseManifest){m.Filename="yevqo_1.2.3_aarch64-other.deb"}},
  {"architecture",func(m *ReleaseManifest){m.Architecture="arm"}},
  {"digest",func(m *ReleaseManifest){m.SHA256=strings.Repeat("b",64)}},
  {"size",func(m *ReleaseManifest){m.Size++}},
  {"published_at",func(m *ReleaseManifest){m.PublishedAt=m.PublishedAt.Add(time.Second)}},
 }
 for _,tt := range tests { t.Run(tt.name,func(t *testing.T){m,pub,_:=testReleaseManifest(t);tt.mutate(&m);if err:=VerifyReleaseManifest(m,pub);err==nil{t.Fatal("tampered release manifest accepted")}}) }
}

func TestReleaseManifestRejectsWrongKeyAndInvalidMetadata(t *testing.T) {
 m,pub,_:=testReleaseManifest(t)
 other,_,err:=GenerateKeyPair();if err!=nil{t.Fatal(err)}
 if err:=VerifyReleaseManifest(m,other);err==nil{t.Fatal("manifest signed by another key accepted")}
 m,pub,_=testReleaseManifest(t);m.Filename="../yevqo.deb"
 if err:=VerifyReleaseManifest(m,pub);err==nil{t.Fatal("unsafe package filename accepted")}
 m,pub,_=testReleaseManifest(t);m.Architecture="amd64"
 if err:=VerifyReleaseManifest(m,pub);err==nil{t.Fatal("wrong architecture accepted")}
}
