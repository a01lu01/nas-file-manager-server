#!/bin/bash
# Local, isolated feed compatibility test. Keeps the R1 production trust key intact.
set -euo pipefail
cd "$(dirname "$0")/.."
scratch=$(mktemp -d "${TMPDIR:-/tmp}/nfm-r1.XXXXXXXX")
trap 'rm -rf -- "$scratch"' EXIT
git archive 0c42229b861c8dcf2aaba78f603c59d6cb1de6a4 worker | tar -x -C "$scratch"
cp worker/release-notes.json "$scratch/target.json"
cd "$scratch/worker"
cat > candidate_test.go <<'GO'
package main
import (
 "encoding/json"
 "fmt"
 "net/http"
 "os"
 "testing"
)

func TestR1Candidate(t *testing.T) {
 if version!="0.3.1" || buildNumber!="4" {t.Fatal("wrong R1 baseline")}
 raw,err:=os.ReadFile("../target.json")
 if err!=nil{t.Fatal(err)}
 for _,platform:=range []string{"darwin-arm64","windows-amd64","linux-amd64"} {
  t.Run(platform,func(t *testing.T) {
   m:=releaseSample()
   if err:=json.Unmarshal(raw,&m);err!=nil{t.Fatal(err)}
   m.Platform=platform
   stem:=fmt.Sprintf("NFM-Media-Worker-%s-b%d-%s",m.Version,m.Build,platform)
   m.File=stem+updateSuffix(platform)
   m.Install=&installAsset{m.File,m.Size,m.Digest}
   if platform=="windows-amd64"{m.Install.File=stem+".zip"}
   if !validAsset(m){t.Fatal("R1 rejected installer identity")}
   s:=testFeed(t,func(w http.ResponseWriter,r *http.Request){
    switch r.URL.Path {
    case "/latest.json": json.NewEncoder(w).Encode(m)
    case "/latest.json.sig": w.Write(make([]byte,64))
    default:t.Errorf("unexpected download %s",r.URL.Path)
    }
   })
   s.platform=platform
   result,err:=s.check(t.Context())
   if err!=nil||result.Status!="available"||result.Auto||result.Current!="0.3.1"||result.CurrentBuild!="4"||result.Version!=m.Version||result.Build!=m.Build||result.Ticket==""{
     t.Fatalf("release detection or signature check failed %s %v",result.Status,err)
   }
   if _,err=s.stage(t.Context(),result.Ticket,t.TempDir(),func(int){});codeOf(err)!="update_signature"{t.Fatal("unsigned stage",err)}
   t.Logf("R1 -> %s build %d available, invalid signature blocked",result.Version,result.Build)
  })
 }
}
GO
go test -count=1 -run '^(TestInstallTransaction|TestInstallWaitsForReceiptsAndResumes|TestInstallJournalAndLock|TestR1Candidate)$' -v .
