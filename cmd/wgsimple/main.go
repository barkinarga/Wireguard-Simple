package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"wireguard-simple/internal/app"
	"wireguard-simple/internal/web"
)

var version = "0.7.0-dev"

func run() error {
	mode := flag.String("mode", "live", "demo (no network changes) or live (Linux only)")
	listen := flag.String("listen", "127.0.0.1:8787", "HTTP listen address")
	dir := flag.String("data-dir", "", "private application data directory (demo: .data/demo, live: /var/lib/wgsimple)")
	iface := flag.String("interface", "wg0", "managed WireGuard interface")
	configDir := flag.String("config-dir", "/etc/wireguard", "WireGuard configuration directory (live Linux only)")
	origin := flag.String("origin", "", "canonical panel origin, e.g. https://vpn.example.com")
	var trustedProxy netip.Addr
	flag.TextVar(&trustedProxy, "trusted-proxy", netip.Addr{}, "trusted reverse proxy IP for authentication rate limiting (sets X-Real-IP)")
	cert := flag.String("tls-cert", "", "TLS certificate file")
	key := flag.String("tls-key", "", "TLS private key file")
	allowHTTP := flag.Bool("allow-http", false, "deprecated compatibility flag; non-loopback listeners always use HTTPS")
	resetAdmin := flag.Bool("reset-admin", false, "remove the administrator account and TOTP, then exit; the next start creates a new setup token (stop service first)")
	resetOTP := flag.Bool("reset-totp", false, "disable TOTP while panel is stopped (local recovery)")
	archive := flag.String("restore-vpn", "", "restore a VPN archive into a fresh directory; read passphrase from stdin")
	resetAccess := flag.String("reset-panel-access", "", "reset panel policy to public, local, or lan, then exit (stop service first)")
	prepareFirewall := flag.Bool("prepare-firewall", false, "configure supported local firewall port permissions")
	prepareNetwork := flag.Bool("prepare-network", false, "prepare managed IPv4 interface, forwarding and NAT, then exit (root, live mode, stop panel first)")
	showVersion := flag.Bool("version", false, "print version")
	flag.Parse()
	if *showVersion {
		fmt.Println(version)
		return nil
	}
	if *mode != "demo" && *mode != "live" {
		return fmt.Errorf("mode must be demo or live")
	}
	if *mode == "live" && runtime.GOOS != "linux" {
		return fmt.Errorf("live mode is Linux-only; no WireGuard operation was performed")
	}
	if !app.ValidInterface(*iface) {
		return fmt.Errorf("invalid interface name")
	}
	loopback, err := app.LoopbackListener(*listen)
	if err != nil {
		return err
	}
	if !loopback && *mode == "demo" {
		return fmt.Errorf("demo mode requires a loopback listener")
	}
	if (*cert == "") != (*key == "") {
		return fmt.Errorf("TLS certificate and key must be specified together")
	}
	if err := app.ValidatePanelOrigin(*origin, loopback); err != nil {
		return err
	}
	if trustedProxy.Zone() != "" || trustedProxy.Unmap().IsUnspecified() || trustedProxy.Unmap().IsMulticast() {
		return fmt.Errorf("trusted proxy must be a single unicast IP address without an IPv6 zone")
	}
	if *allowHTTP && !loopback {
		fmt.Fprintln(os.Stderr, "--allow-http is deprecated: public panel access now uses HTTPS.")
	}
	if *dir == "" {
		if *mode == "demo" {
			*dir = ".data/demo"
		} else {
			*dir = "/var/lib/wgsimple"
		}
	}
	absolute, err := filepath.Abs(*dir)
	if err != nil {
		return err
	}
	unlock, err := app.LockData(absolute)
	if err != nil {
		return err
	}
	defer unlock()
	if *resetAccess != "" {
		if err := app.ResetPanelAccess(absolute, *resetAccess); err != nil {
			return err
		}
		fmt.Println("Panel access reset. Start the service to apply it; administrator credentials are unchanged.")
		return nil
	}
	store, err := app.OpenStore(absolute, *iface)
	if err != nil {
		return err
	}
	defer store.Close()
	if *resetAdmin {
		if err := store.ResetAdmin(); err != nil {
			return err
		}
		fmt.Printf("Administrator removed. Start the service, then read the new setup token: %s\n", filepath.Join(absolute, "setup-token"))
		return nil
	}
	if *resetOTP {
		if err := store.ResetTwoFactor(); err != nil {
			return err
		}
		fmt.Println("TOTP disabled. Start the service and sign in with the password.")
		return nil
	}
	if *archive != "" {
		if *mode != "live" {
			return fmt.Errorf("migration requires live mode")
		}
		cfg := filepath.Join(*configDir, *iface+".conf")
		if _, e := os.Lstat(cfg); !os.IsNotExist(e) {
			return fmt.Errorf("refusing to overwrite existing VPN configuration")
		}
		if _, e := os.Stat(filepath.Join("/sys/class/net", *iface)); !os.IsNotExist(e) {
			return fmt.Errorf("refusing to replace an existing interface")
		}
		raw, e := os.ReadFile(*archive)
		if e != nil {
			return e
		}
		line, e := bufio.NewReader(os.Stdin).ReadString('\n')
		if e != nil {
			return fmt.Errorf("read a newline-terminated passphrase from stdin")
		}
		return store.RestoreFresh(string(raw), strings.TrimRight(line, "\r\n"), *iface)
	}
	actual, err := store.Server()
	if err != nil {
		return err
	}
	if actual.Interface != *iface {
		return fmt.Errorf("data directory belongs to interface %s", actual.Interface)
	}
	if *prepareFirewall {
		if *mode != "live" {
			return fmt.Errorf("firewall preparation requires live mode")
		}
		_ = os.Setenv("LC_ALL", "C")
		message, err := app.PrepareFirewall(context.Background(), store, *listen)
		if err != nil {
			return err
		}
		fmt.Println(message)
		return nil
	}
	if *prepareNetwork {
		if *mode != "live" {
			return fmt.Errorf("network preparation requires live mode")
		}
		_ = os.Setenv("LC_ALL", "C")
		if err := app.PrepareInternet(context.Background(), store, *configDir); err != nil {
			return err
		}
		fmt.Println("Managed IPv4 VPN interface, forwarding and NAT are ready.")
		return nil
	}
	*cert, *key, err = app.PanelTLS(*listen, *origin, absolute, *cert, *key)
	if err != nil {
		return err
	}
	var engine app.Engine = app.NewDemoEngine()
	if *mode == "live" {
		// Command output is parsed; keep it independent of the system language.
		_ = os.Setenv("LC_ALL", "C")
		engine = &app.LiveEngine{ConfigDir: *configDir}
	}
	service, err := app.NewService(store, engine, *mode, version)
	if err != nil {
		return err
	}
	service.Log = os.Stderr
	server, err := app.NewHTTP(service, web.Files(), *origin, *cert != "" || strings.HasPrefix(*origin, "https://"), trustedProxy)
	if err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	monitor := make(chan struct{})
	go func() { defer close(monitor); service.Run(ctx) }()
	scheme := "http"
	if *cert != "" {
		scheme = "https"
	}
	if *cert == filepath.Join(absolute, "panel-tls.pem") {
		fmt.Printf("Self-signed HTTPS identity: %s. Verify its SHA-256 fingerprint over SSH before accepting the browser warning.\n", *cert)
	}
	fmt.Printf("WireGuard Simple %s · %s\nLocal: %s://%s\n", version, *mode, scheme, *listen)
	if *mode == "demo" {
		fmt.Println("Demo: simulated peers; no VPN, DNS, route, or firewall changes.")
	} else if !store.HasAdmin() {
		fmt.Printf("First setup: read the private token file %s locally. Do not share it.\n", filepath.Join(absolute, "setup-token"))
	}
	err = app.Serve(ctx, server.Handler(), *listen, *cert, *key)
	// Requests and polling have to finish before pending totals are saved and
	// the deferred calls close the database and release the data lock.
	cancel()
	<-monitor
	if flushErr := service.Flush(); flushErr != nil {
		fmt.Fprintln(os.Stderr, "Could not save the latest traffic totals:", flushErr)
	}
	return err
}
func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
