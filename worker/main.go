package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"io"
	"os"
	"os/signal"
	"strings"
)

const version = "0.2.7"
const buildNumber = "2"

func nodeKey() (string, error) {
	path := os.Getenv("NFM_API_KEY_FILE")
	if path == "" {
		return os.Getenv("NFM_API_KEY"), nil
	}
	return readWorkerKey(path)
}

func readWorkerKey(path string) (string, error) {
	f, err := openNoFollow(path, os.O_RDONLY, 0)
	if err != nil {
		return "", fault("node_key_unavailable")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || !private(info, 0o600) {
		return "", fault("node_key_permissions")
	}
	raw, err := io.ReadAll(io.LimitReader(f, 259))
	if err != nil || len(raw) > 258 {
		return "", fault("node_key_invalid")
	}
	return strings.TrimRight(string(raw), "\r\n"), nil
}

func command(ctx context.Context, args []string) (any, error) {
	if len(args) == 1 && args[0] == "version" {
		return map[string]string{"version": version, "build": buildNumber}, nil
	}
	if len(args) == 0 || (args[0] != "doctor" && args[0] != "check-once" && args[0] != "encode-local" && args[0] != "heif-local" && args[0] != "run") {
		return nil, fault("usage")
	}
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	config := flags.String("config", "", "Configuration file")
	var source *string
	var profileName *string
	var destination *string
	var jpegQuality *int
	var desktopIPC *bool
	if args[0] == "run" {
		desktopIPC = flags.Bool("desktop-ipc", false, "Read credentials from stdin and expose local loopback IPC")
	}
	if args[0] == "heif-local" {
		source = flags.String("source", "", "Local HEIC or HEIF image")
		destination = flags.String("output", "", "JPEG destination")
		jpegQuality = flags.Int("quality", 90, "JPEG quality")
	}
	if args[0] == "encode-local" {
		source = flags.String("source", "", "Local MOV or MP4 sample")
		profileName = flags.String("profile", "", "Named encoding profile from configuration")
	}
	if err := flags.Parse(args[1:]); err != nil || *config == "" || flags.NArg() != 0 {
		return nil, fault("usage")
	}
	settings, err := readSettings(*config)
	if err != nil {
		return nil, err
	}
	var profile selectedProfile
	if args[0] == "encode-local" {
		profile, err = settings.selectProfile(*profileName)
		if err != nil {
			return nil, err
		}
	}
	if err := settings.resourceCheck(localLimits()); err != nil {
		return nil, err
	}
	work, err := openWorkArea(settings)
	if err != nil {
		return nil, err
	}
	defer work.close()
	if err := settings.checkTools(ctx); err != nil {
		return nil, err
	}
	if args[0] == "doctor" {
		free, err := work.free()
		if err != nil {
			return nil, err
		}
		used, err := work.used()
		if err != nil {
			return nil, err
		}
		return map[string]any{"status": "ready", "version": version, "build": buildNumber, "tool_version": settings.ToolVersion,
			"mount": settings.Mount, "disk_available_bytes": free, "work_used_bytes": used,
			"work_quota_bytes": settings.Quota, "cpu_list": settings.CPUList, "decode_threads": settings.Threads,
			"process_limits": localLimits(), "encoders": settings.availableEncoders(ctx), "encoding_profiles": work.profileRefs()}, nil
	}
	if args[0] == "encode-local" {
		return work.encodeTrial(ctx, *source, profile)
	}
	if args[0] == "heif-local" {
		return settings.convertHEIF(ctx, *source, *destination, *jpegQuality)
	}
	serverURL := os.Getenv("NFM_SERVER_URL")
	var key, ipcToken string
	var desktopCancel context.CancelCauseFunc
	if desktopIPC != nil && *desktopIPC {
		stdinReader := bufio.NewReader(os.Stdin)
		boot, err := readDesktopBootstrap(stdinReader)
		if err != nil {
			return nil, err
		}
		serverURL, key, ipcToken = boot.ServerURL, boot.APIKey, boot.IPCToken
		ctx, desktopCancel = context.WithCancelCause(ctx)
		defer desktopCancel(nil)
		go watchDesktopStdin(stdinReader, desktopCancel)
	} else {
		key, err = nodeKey()
		if err != nil {
			return nil, err
		}
	}
	api, err := newAPI(serverURL, key)
	if err != nil {
		return nil, err
	}
	defer api.http.CloseIdleConnections()
	if args[0] == "run" {
		if settings.Shared != nil {
			resourceKey, _ := readWorkerKey(os.Getenv("NFM_RESOURCE_KEY_FILE"))
			work.shared, err = newSharedScheduler(settings, resourceKey)
			if err != nil {
				return nil, err
			}
			defer work.shared.close()
		}
	}
	if err := work.attachControl(ctx); err != nil {
		return nil, err
	}
	api.renewals = api.separate()
	defer api.renewals.http.CloseIdleConnections()
	if work.node.protocol != "legacy" || args[0] == "run" && (os.Getenv("NFM_MEDIA_CONSOLE_ADDR") != "" || os.Getenv("NFM_MEDIA_CONSOLE_SOCKET") != "" || ipcToken != "") {
		stopRecorder := work.startRecorder()
		defer stopRecorder()
	}
	stopReporting := work.startReporting(ctx, api)
	defer stopReporting()
	if args[0] == "run" {
		if ipcToken != "" {
			_, stopIPC, err := work.serveDesktopIPC(ctx, ipcToken, desktopCancel)
			if err != nil {
				return nil, err
			}
			defer stopIPC()
		}
		stopConsole := work.serveConsole(ctx, api, consoleAssets())
		defer stopConsole()
		return work.runManaged(ctx, api)
	}
	return work.observedSlot(ctx, api, "active.json")
}

func main() {
	initProcess()
	ctx, stop := signal.NotifyContext(context.Background(), shutdownSignals()...)
	defer stop()
	out, err := command(ctx, os.Args[1:])
	if err != nil {
		json.NewEncoder(os.Stderr).Encode(map[string]string{"status": "stopped", "code": codeOf(err)})
		os.Exit(1)
	}
	json.NewEncoder(os.Stdout).Encode(out)
}
