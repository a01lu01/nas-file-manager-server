package server

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

func TestWatchRecursiveRulesAndNodeScope(t *testing.T) {
	s, cat, saved := watchFixture(t)
	probe := func(string) (bool, bool) { return true, true }
	saved.StorageWatches[0].MediaDirectory = "dept"
	c, _, _, err := s.resolveStorage(saved, cat, false, probe)
	if err != nil {
		t.Fatal(err)
	}
	rules := c.FileMonitoring.VideoRegistrationFor("teaching")
	same, other := rules.AutomaticOutputStems("dept/lesson/a.MOV")
	if !slices.Equal(same, []string{"dept/lesson/a", "dept/lesson/a_压缩", "dept/lesson/a-压缩", "dept/lesson/a-1", "dept/lesson/a_1"}) || len(other) > 0 {
		t.Fatal(same, other)
	}
	if rules.Managed("dept-other/a.mov") || rules.Managed("dept/../other/x.mov") || rules.Managed("dept") {
		t.Fatal("scope escape")
	}
	if c.FileMonitoring.AutomaticMediaFor("teaching") != nil {
		t.Fatal("unexpected dispatch")
	}
	suffixes := []string{"_done"}
	saved.RecordingSuffixes = &suffixes
	c, _, _, err = s.resolveStorage(saved, cat, false, probe)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(c.FileMonitoring.VideoRegistrationFor("teaching").OutputSuffixes, suffixes) {
		t.Fatal("global defaults")
	}
	saved.Registration = map[string]config.VideoRegistration{"teaching": {OutputSuffixes: []string{"_ok"}, AutomaticReplacements: []config.VideoOutputDirectory{{SourceDirectory: "dept/lesson", OutputDirectory: "dept/out"}}}}
	c, _, _, err = s.resolveStorage(saved, cat, false, probe)
	if err != nil {
		t.Fatal(err)
	}
	same, other = c.FileMonitoring.VideoRegistrationFor("teaching").AutomaticOutputStems("dept/lesson/a.mov")
	if !slices.Equal(same, []string{"dept/lesson/a", "dept/lesson/a_done"}) || !slices.Equal(other, []string{"dept/out/a", "dept/out/a_done"}) {
		t.Fatal(same, other)
	}
	empty := []string{}
	saved.RecordingSuffixes = &empty
	c, _, _, err = s.resolveStorage(saved, cat, false, probe)
	if err != nil {
		t.Fatal(err)
	}
	rules = c.FileMonitoring.VideoRegistrationFor("teaching")
	same, other = rules.AutomaticOutputStems("dept/lesson/a.mov")
	if !slices.Equal(same, []string{"dept/lesson/a"}) || !slices.Equal(other, []string{"dept/out/a"}) ||
		!slices.Equal(rules.AutomaticSourceStems("dept/lesson/a_ok.mp4"), []string{"dept/lesson/a_ok"}) ||
		!slices.Equal(saved.Registration["teaching"].OutputSuffixes, []string{"_ok"}) {
		t.Fatal("cleared suffixes must allow exact stems only and preserve stored input", same, other)
	}
	saved.StorageWatches[0].MediaDirectory = "dept/out"
	c, _, _, err = s.resolveStorage(saved, cat, false, probe)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.FileMonitoring.VideoRegistrationFor("teaching").AutomaticReplacements) != 0 {
		t.Fatal("old scope")
	}
	f, _, _ := nodeFixture(t)
	n := f.app
	n.config.FileMonitoring = c.FileMonitoring
	n.config.MediaVerification.Workers[0].FollowMediaWatches = true
	n.fleet.registry.Store(&nodeRegistry{Policies: map[string]nodePolicy{"worker": {Roots: []string{"test"}, Mode: "managed"}}})
	worker, ok := n.configuredWorker("worker")
	if !ok || !slices.Contains(worker.RootIDs, "teaching") || !n.mediaPathsAllowed("teaching", "dept/out/a.mp4") ||
		n.mediaPathsAllowed("teaching", "dept/lesson/a.mov") || n.withinMediaTask(store.MediaCheck{RootID: "teaching", Inputs: store.MediaCheckInputs{Source: store.VideoAsset{Path: "dept/outside/x.mov"}}}) {
		t.Fatal(worker)
	}
	n.fleet.registry.Store(&nodeRegistry{Policies: map[string]nodePolicy{"worker": {Roots: []string{"test"}, Mode: "managed", Pinned: true}}})
	worker, _ = n.configuredWorker("worker")
	if slices.Contains(worker.RootIDs, "teaching") {
		t.Fatal("explicit policy lost")
	}
	saved.StorageWatches[0].Media = false
	saved.StorageWatches[0].MediaDirectory = ""
	c, _, _, err = s.resolveStorage(saved, cat, false, probe)
	if err != nil {
		t.Fatal(err)
	}
	n.config.FileMonitoring = c.FileMonitoring
	if slices.Contains(n.workerRoots(""), "teaching") {
		t.Fatal("inactive root still available")
	}
}

func TestManagedWatchTemplateManualAndExplicit(t *testing.T) {
	s, cat, saved := watchFixture(t)
	s.baseConfig.Principals[2].Grants = nil
	s.baseConfig.FileMonitoring.Roots = append(s.baseConfig.FileMonitoring.Roots, config.MonitorRoot{RootID: "test", Path: s.baseConfig.Roots[0].Path})
	s.baseConfig.MediaVerification = &config.MediaVerification{
		Workers:       []config.MediaVerificationWorker{{PrincipalID: "worker", NodeProtocol: "managed", RootIDs: []string{"test"}, FollowMediaWatches: true}},
		WatchTemplate: &config.AutomaticMedia{Dispatch: "manual", Directory: ".", MinBytes: 1, SkipBitrateBPS: 12345, Profile: config.MediaEncodingProfile{Name: "cpu", Revision: strings.Repeat("a", 64)}}}
	saved.StorageWatches[0].MediaDirectory = "video"
	for _, mode := range []string{"manual", "automatic"} {
		c, _, _, err := s.resolveStorage(saved, cat, false, func(string) (bool, bool) { return true, true })
		if err != nil {
			t.Fatal(err)
		}
		rule := c.FileMonitoring.AutomaticMediaFor("teaching")
		if rule == nil || rule.Dispatch != mode || rule.IncludesPath("video-x/1.mov") || !rule.IncludesPath("video/a/b.MOV") {
			t.Fatal(rule)
		}
		saved.Dispatch = map[string]string{"teaching": "automatic"}
	}
}

func TestPlaybackSocketRequiresExactProof(t *testing.T) {
	short, err := os.MkdirTemp("/tmp", "nfm-v-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(short) })
	s := Server{restartDir: short}
	listener, err := net.Listen("unix", filepath.Join(s.restartDir, "control.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	id := strings.Repeat("a", 32)
	if s.watchReadAllowed(context.Background(), "/etc/passwd", id, id) {
		t.Fatal("unsafe request")
	}
	for _, answer := range []string{"unavailable\n", "allowed\n", "allowed extra\n"} {
		done := make(chan string, 1)
		go func() {
			c, err := listener.Accept()
			if err != nil {
				return
			}
			defer c.Close()
			line, _ := bufio.NewReader(c).ReadString('\n')
			fmt.Fprint(c, answer)
			done <- line
		}()
		got := s.watchReadAllowed(context.Background(), id, id, id)
		if got != (answer == "allowed\n") {
			t.Fatal(answer, got)
		}
		select {
		case line := <-done:
			if line != "playback "+id+" "+id+" "+id+"\n" {
				t.Fatal(line)
			}
		case <-time.After(time.Second):
			t.Fatal("no request")
		}
	}
}
