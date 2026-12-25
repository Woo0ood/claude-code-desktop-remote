package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"ccdr/internal/admin"
	"ccdr/internal/auth"
	"ccdr/internal/clihost"
	"ccdr/internal/config"
	"ccdr/internal/desktop"
	"ccdr/internal/httpapi"
	"ccdr/internal/logbuf"
	"ccdr/internal/logfile"
	"ccdr/internal/platform"
	"ccdr/internal/sessions"
	"ccdr/internal/webui"
)

func run(cfg *config.Config, clientPort, adminPort int, restart func() error) error {
	signals, unsubscribe := platform.ShutdownContext()
	defer unsubscribe()
	ctx, stop := context.WithCancel(signals)
	defer stop()
	started := time.Now()
	logs := logbuf.New(500)
	// Off unless the admin page turned it on; a file that cannot be opened leaves the log in memory only.
	logFile := logfile.New(filepath.Join(cfg.Home, "logs"))
	defer logFile.Close()
	var logFileErr error
	if cfg.LogFile {
		logFileErr = logFile.SetEnabled(true)
	}
	logOut := io.MultiWriter(os.Stderr, logs, logFile)
	log.SetOutput(logOut)
	logger := log.New(logOut, "ccdr: ", log.LstdFlags)
	if logFileErr != nil {
		logger.Printf("warning: log file unavailable, keeping the log in memory only: %v", logFileErr)
	}

	if err := applyPorts(cfg, clientPort, adminPort); err != nil {
		return err
	}
	// Keep the original address configuration for any subsequent backend switch.
	bind := *cfg
	if err := restoreRestartPorts(&bind); err != nil {
		return err
	}
	proxies, err := auth.ParseTrustedProxies(cfg.TrustedProxies)
	if err != nil {
		return err
	}
	devices, err := auth.OpenDevices(cfg.Home)
	if err != nil {
		return fmt.Errorf("open devices: %w", err)
	}
	require := func(next http.Handler) http.Handler { return devices.Require(proxies, next) }
	pages, err := webui.New(cfg.WebDist, require)
	if err != nil {
		return err
	}

	control, err := webui.Admin(cfg.WebDist)
	if err != nil {
		return err
	}

	build, err := webui.BuildVersion(cfg.WebDist)
	if err != nil {
		return err
	}
	var reader *desktop.Reader
	var manager *clihost.Manager
	var cliResumeOffReason func() string
	appDir, snapshotHome := cfg.ClaudeAppDir, cfg.Home
	fileOnly := os.Getenv("CCDR_SNAPSHOT_FILE_ONLY") == "1"
	if cfg.Backend == config.BackendCLI {
		manager, err = clihost.New(cfg, logger)
		if err != nil {
			return err
		}
		reader = desktop.NewHostReader(manager, logger)
		cliResumeOffReason = manager.ResumeOffReason
		appDir = filepath.Join(cfg.Home, "cli")
		snapshotHome, fileOnly = appDir, false
	} else {
		reader = desktop.NewReader(cfg.CDPPort, logger)
	}
	snapshots := desktop.NewSnapshots(snapshotHome, appDir, reader, fileOnly)
	var sessionStore *sessions.Store
	system := platform.Current()
	runtime := config.NewRuntime(cfg)
	if manager != nil {
		manager.SetDefaults(runtime.NewSession)
		manager.UseCLISettings(runtime)
		sessionStore = manager.Sessions()
	} else {
		sessionStore = sessions.New(appDir, cfg.ClaudeConfigDir)
	}
	read := httpapi.NewReadAPI(ctx, cfg, sessionStore, reader, snapshots, system, devices, build, logger)
	read.SetRuntime(runtime)
	read.SetVersion(version)
	if manager != nil {
		read.SetClaudeVersion(func(ctx context.Context) (string, error) {
			v, err := clihost.ProbeVersion(ctx, runtime.CLI().Command)
			return strings.TrimSuffix(v, " (Claude Code)"), err
		})
	} else {
		read.SetClaudeVersion(func(ctx context.Context) (string, error) {
			health, err := reader.Check(ctx)
			return health.Version, err
		})
	}
	directories := sessionDirectories{reader: reader}
	if manager != nil {
		directories.additional = manager.AdditionalDirectories
	}
	files := httpapi.NewFileAPI(sessionStore, directories, filepath.Join(cfg.Home, "uploads"), cfg.ClaudeConfigDir)
	if err := files.SetWidgetScriptSources(cfg.WidgetScriptSources); err != nil {
		return fmt.Errorf("configure widget script sources: %w", err)
	}
	discovery := httpapi.NewDiscoveryAPI(reader, sessionStore)
	discovery.FolderStatus = read.FolderStatus
	writer := desktop.NewWriter(reader)
	ui := desktop.NewUI(writer, system, runtime.IdleGateSeconds)
	jobs := httpapi.NewJobs(read)
	controls := httpapi.NewControlsAPI(read, jobs, reader, reader, writer)
	changes := httpapi.NewChangesAPI(sessionStore, reader, system, cfg.ClaudeConfigDir)
	pr := httpapi.NewPRAPI(sessionStore, reader, system, cfg.ClaudeConfigDir)
	tasks := httpapi.NewTasksAPI(reader, writer)
	rewind := httpapi.NewRewindAPI(sessionStore, reader, writer)
	start := httpapi.NewStartAPI(sessionStore, read.ModelsCache(), runtime.NewSession, system, reader, writer)
	if manager != nil {
		start.AllowHomePaths()
		start.SetCLIRepositoryOpener(platform.OpenCLIRepository)
		changes.SetCLIRepositoryOpener(manager.OpenSessionRepository)
		pr.SetCLIRepositoryOpener(manager.OpenSessionRepository)
	}
	schedule := httpapi.NewScheduleAPI(reader, writer)
	mcp := httpapi.NewMCPAPI(reader, writer)
	suggestion := httpapi.NewSuggestionAPI(reader)
	resume := httpapi.NewResumeAPI(reader, writer)
	uploads := httpapi.NewUploadAPI(cfg.Home)
	if err := uploads.StartupError(); err != nil {
		return fmt.Errorf("sweep partial uploads: %w", err)
	}
	start.AcceptUploads(uploads.Resolve, uploads.Dir())
	send, err := httpapi.OpenSend(cfg.Home, read, writer, uploads.Resolve)
	if err != nil {
		return fmt.Errorf("open send outbox: %w", err)
	}
	prompts := httpapi.NewPromptAPI(sessionStore, reader, writer, ui, jobs, httpapi.AnswerSenderFunc(
		func(ctx context.Context, origin httpapi.Origin, id, text string, attachments []string, cmid string, bridgeOnly bool) error {
			_, err := send.Send(ctx, origin, id, text, attachments, cmid, bridgeOnly)
			return err
		},
	))
	actions, err := httpapi.OpenSessionActions(cfg.Home, jobs, desktop.NewSessionActions(writer, ui))
	if err != nil {
		return fmt.Errorf("open session actions: %w", err)
	}
	push, err := httpapi.OpenPushWithOrigins(cfg.Home, cfg.PushSubject, devices, cfg.PushOrigins)
	if err != nil {
		return fmt.Errorf("open push: %w", err)
	}
	read.SetPushPublicKey(push.PublicKey())
	push.SetAttention(read, prompts.PeekPermission)

	appListener, err := listenWithRetry("tcp", bind.AppAddr)
	if err != nil {
		return fmt.Errorf("listen for phone requests: %w", err)
	}
	defer appListener.Close()

	adminListener, err := listenWithRetry("tcp4", bind.AdminAddr)
	if err != nil {
		return fmt.Errorf("listen for admin requests: %w", err)
	}
	defer adminListener.Close()

	limiter := &auth.Limiter{}
	codes := auth.NewPairCodes(limiter)
	passwords, err := auth.OpenPairPasswords(cfg.Home, limiter)
	if err != nil {
		return fmt.Errorf("open pairing password: %w", err)
	}
	finishRevocations, err := devices.TrackRevocations()
	if err != nil {
		return err
	}
	links := auth.NewPairLinks(appListener.Addr().String(), cfg.PublicURL, codes)
	deviceAPI := httpapi.NewDeviceAPI(devices, links)
	deviceAPI.SetPushCount(push.DevicePushCount)
	pairing := auth.Pairing(devices, codes, proxies, passwords, push.DevicePaired)
	phone := newPhoneMux(pairing, require, pages, logger, read, files, devices.Active,
		discovery.Routes(), send.Routes(), prompts.Routes(),
		actions.Routes(), uploads.Routes(), push.Routes(), deviceAPI.Routes(),
		controls.Routes(), changes.Routes(), pr.Routes(), tasks.Routes(),
		rewind.Routes(), start.Routes(), schedule.Routes(), mcp.Routes(),
		suggestion.Routes(), resume.Routes(),
	)

	var workers sync.WaitGroup
	if manager != nil {
		workers.Go(func() { manager.Run(ctx) })
	}
	workers.Go(func() { reader.Run(ctx) })
	workers.Go(func() { snapshots.Run(ctx) })
	workers.Go(read.Run)
	workers.Go(func() { send.Run(ctx) })
	workers.Go(func() { actions.Run(ctx) })
	workers.Go(func() { prompts.Run(ctx) })
	workers.Go(func() { push.Run(ctx) })
	workers.Go(func() { push.RunPairNotifications(ctx) })
	cdpControl := admin.CDPControl{ConfiguredPort: cfg.CDPPort}
	if cfg.Backend == config.BackendDesktop {
		cdpControl.Reader = reader
		cdpControl.Save = func(port int) error { return config.SaveCDPPort(cfg.Home, port) }
	}
	var restarting atomic.Bool

	listeners := []struct {
		name    string
		socket  net.Listener
		handler http.Handler
	}{
		{"phone", appListener, phoneHostGuard(cfg, appListener.Addr().String(), runtime.PublicURL, phone)},
		{"admin", adminListener, admin.New(adminListener.Addr().String(), links, devices, passwords, control, admin.Deps{
			CDP: cdpControl,
			Connection: &admin.BackendControl{
				Home: cfg.Home, GOOS: goruntime.GOOS, Lock: cfg.BackendLock,
				CLI: runtime.CLI, ProbeCLI: clihost.ProbeVersion,
				Restart: func() {
					restarting.Store(true)
					stop()
				},
			},
			Version:      version,
			Backend:      cfg.Backend,
			Started:      started,
			PhoneAddr:    appListener.Addr().String(),
			PublicURL:    runtime.PublicURL,
			KnownVersion: desktop.KnownVersion,
			Folders:      discovery.FolderSummaries,
			PushCount:    push.DevicePushCount,
			TestPush:     push.TestDevice,
			Settings: admin.NewSettingsStore(cfg, runtime, push,
				read.ModelsCache().Resolves, func() []string {
					models, cancel := context.WithTimeout(ctx, 5*time.Second)
					defer cancel()
					return controls.ModelNames(models)
				}, func(publicURL string) {
					links.SetPublic(publicURL)
					push.SetSubject(config.PushSubjectFor(cfg.ExplicitPushSubject, publicURL))
					logger.Printf("public URL set to %q", publicURL)
				}, clihost.ProbeVersion, cliResumeOffReason, logFile),
			Logs: logs.Lines,
		})},
	}

	servers := make([]*http.Server, 0, len(listeners))
	serveErr := make(chan error, len(listeners))
	for _, listener := range listeners {
		server := &http.Server{
			Handler:           listener.handler,
			ErrorLog:          logger,
			ReadHeaderTimeout: 5 * time.Second,
		}
		servers = append(servers, server)
		logger.Printf("%s listening on %s", listener.name, listener.socket.Addr())
		go func() {
			err := server.Serve(listener.socket)
			if errors.Is(err, http.ErrServerClosed) {
				serveErr <- nil
				return
			}
			serveErr <- fmt.Errorf("serve %s requests: %w", listener.name, err)
		}()
	}

	select {
	case <-ctx.Done():
	case err = <-serveErr:
	}
	stop()
	shutdownErr := shutdown(servers)
	workers.Wait()
	if shutdownErr == nil {
		finishRevocations()
	}
	if restarting.Load() {
		if shutdownErr != nil {
			logger.Print(shutdownErr)
		}
		if err := restartServer(cfg, appListener.Addr().(*net.TCPAddr), adminListener.Addr().(*net.TCPAddr), restart); err != nil {
			return fmt.Errorf("restart ccdr: %w", err)
		}
	}
	return errors.Join(err, shutdownErr)
}

func newPhoneMux(pairing http.Handler, require func(http.Handler) http.Handler, pages http.Handler, logger *log.Logger,
	read *httpapi.ReadAPI, files *httpapi.FileAPI, active func(string) bool, routes ...map[string]http.HandlerFunc,
) http.Handler {
	phone := http.NewServeMux()
	phone.Handle("/p", pairing)
	phone.Handle("/p/", pairing)
	phone.Handle("/pair", pairing)
	phone.Handle("/api/admin", http.NotFoundHandler())
	phone.Handle("/api/admin/", http.NotFoundHandler())
	phone.Handle("/", httpapi.New(require, pages, logger, read, append([]map[string]http.HandlerFunc{files.Routes()}, routes...)...))
	preview := files.PreviewHandler(active)
	// Give preview paths to their handler before ServeMux can redirect a
	// request with dot segments to a different path.
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isPreviewPath(r.URL.Path) || isPreviewPath(path.Clean(r.URL.Path)) {
			preview.ServeHTTP(w, r)
			return
		}
		phone.ServeHTTP(w, r)
	})
}

func isPreviewPath(path string) bool {
	return path == "/preview" || strings.HasPrefix(path, "/preview/")
}

type sessionDirectories struct {
	reader     *desktop.Reader
	additional func(string) []string
}

func (d sessionDirectories) AdditionalDirectories(id string) []string {
	if d.additional == nil {
		return nil
	}
	return d.additional(id)
}

func (d sessionDirectories) ListSessionDirectory(ctx context.Context, id, dir string) ([]httpapi.DirEntry, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Second)
	defer cancel()
	var entries []httpapi.DirEntry
	err := d.reader.ReadJSON(ctx, "listSessionDirectory", "list_session_directory", &entries, id, dir)
	var missing *desktop.InterfaceUnavailable
	if errors.As(err, &missing) {
		return nil, errors.Join(httpapi.ErrDirectoryInterfaceUnavailable, err)
	}
	return entries, err
}

// phoneHostGuard admits the bound address, loopback names and the current public URL's host.
// publicURL is read on every request so a public URL saved from the admin page applies at once.
func phoneHostGuard(cfg *config.Config, boundAddr string, publicURL func() string, next http.Handler) http.Handler {
	_, port, _ := net.SplitHostPort(boundAddr)
	allowed := map[string]bool{
		strings.ToLower(cfg.AppAddr):        true,
		strings.ToLower(boundAddr):          true,
		net.JoinHostPort("127.0.0.1", port): true,
		net.JoinHostPort("localhost", port): true,
	}
	// Keep LAN and Tailscale IP addresses usable when the public URL points at
	// a proxied hostname such as a Tailscale Serve HTTPS name.
	for _, host := range localInterfaceHosts(port) {
		allowed[host] = true
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := strings.ToLower(r.Host)
		if host == "" || !allowed[host] && !publicHost(publicURL(), host) {
			http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// localInterfaceHosts returns host:port forms of this machine's non-loopback,
// non-link-local interface addresses.
func localInterfaceHosts(port string) []string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	hosts := make([]string, 0, len(addrs))
	for _, addr := range addrs {
		ipNet, ok := addr.(*net.IPNet)
		if !ok || ipNet.IP.IsLoopback() || ipNet.IP.IsLinkLocalUnicast() || ipNet.IP.IsUnspecified() {
			continue
		}
		ip := ipNet.IP
		if v4 := ip.To4(); v4 != nil {
			ip = v4
		}
		hosts = append(hosts, strings.ToLower(net.JoinHostPort(ip.String(), port)))
	}
	return hosts
}

// publicHost reports whether host is the public URL's host, with or without its default port.
func publicHost(publicURL, host string) bool {
	public, err := url.Parse(strings.TrimSpace(publicURL))
	if err != nil || public.Hostname() == "" || (public.Scheme != "https" && public.Scheme != "http") {
		return false
	}
	want, port := strings.ToLower(public.Host), public.Port()
	if host == want {
		return true
	}
	defaultPort := map[string]string{"https": "443", "http": "80"}[public.Scheme]
	switch {
	case port == "":
		return host == want+":"+defaultPort
	case port == defaultPort:
		return host == strings.TrimSuffix(want, ":"+port)
	}
	return false
}

func shutdown(servers []*http.Server) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, len(servers))

	for _, server := range servers {
		go func() {
			err := server.Shutdown(ctx)
			if err != nil {
				_ = server.Close()
			}
			done <- err
		}()
	}
	var shutdownErr error
	for range servers {
		shutdownErr = errors.Join(shutdownErr, <-done)
	}
	if shutdownErr != nil {
		return fmt.Errorf("shut down listeners: %w", shutdownErr)
	}
	return nil
}
