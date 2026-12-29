package app

import (
	"context"
	"regexp"
	"strings"
	"testing"
	"time"
)

// wg-quick and the mobile apps use the file name as the interface name.
var tunnelFile = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_=+.-]{0,14}\.conf$`)

func TestExportedFileNameIsAValidTunnelName(t *testing.T) {
	for name, want := range map[string]string{
		"MacBook Pro":        "MacBook-Pro.conf",
		"iPhone 16":          "iPhone-16.conf",
		"Çağrı'nın İşi":      "Cagri-nin-Isi.conf",
		"  ../../etc/passwd": "etc-passwd.conf",
	} {
		if got := configFilename(Peer{ID: "abcDEF_-12345678", Name: name}); got != want {
			t.Errorf("%q: got %q, want %q", name, got, want)
		}
	}
	a := configFilename(Peer{ID: "aaaaaaaaaaaaaaaa", Name: "Office laptop Ali"})
	b := configFilename(Peer{ID: "bbbbbbbbbbbbbbbb", Name: "Office laptop Ayse"})
	if a == b {
		t.Fatal("shortened names must stay distinct", a)
	}
	for _, name := range []string{"Office laptop Ali", "手机", "!!!", strings.Repeat("ş", 64), "-a"} {
		if got := configFilename(Peer{ID: "_-aZ019876543210", Name: name}); !tunnelFile.MatchString(got) {
			t.Errorf("%q exports unusable file %q", name, got)
		}
	}
}

func TestConfigDownloadUsesClientName(t *testing.T) {
	store, _, server := fixture(t, "demo")
	h := server.Handler()
	cookie, _ := demoLogin(t, h)
	peers, _ := store.Peers()
	w := request(h, "GET", "/api/peers/"+peers[0].ID+"/config", nil, cookie, "")
	if got := w.Header().Get("Content-Disposition"); got != `attachment; filename="MacBook-Pro.conf"` {
		t.Fatal(got)
	}
}

func TestExpiredClientCanBeEditedWithoutNewExpiry(t *testing.T) {
	store, service, _ := fixture(t, "demo")
	server, _ := store.Server()
	peers, _ := store.Peers()
	expired := time.Now().Add(-time.Hour).UTC()
	peers[0].ExpiresAt, peers[0].Enabled = &expired, false
	if err := store.SaveControl(server, peers); err != nil {
		t.Fatal(err)
	}
	// Browser date inputs have minute precision.
	shown := expired.Truncate(time.Minute)
	edit := ClientChange{IDs: []string{peers[0].ID}, Action: "edit", Name: "Renamed", ExpiresAt: &shown}
	if err := service.changeClients(context.Background(), edit); err != nil {
		t.Fatal("unchanged past expiry rejected:", err)
	}
	after, _ := store.Peers()
	if after[0].Name != "Renamed" || after[0].Enabled || !after[0].ExpiresAt.Equal(expired) {
		t.Fatal("edit changed access or expiry")
	}
	other := expired.Add(-24 * time.Hour)
	edit.ExpiresAt = &other
	if service.changeClients(context.Background(), edit) == nil {
		t.Fatal("a new past expiry must still be rejected")
	}
}

func TestAutomaticAddressSkipsRoutedAndIPv6Clients(t *testing.T) {
	server := DefaultServer("wg0")
	peers := []Peer{
		{Address: "10.64.0.2/32, 192.168.10.0/24"},
		{Address: "10.64.0.3/32, fd00::3/128"},
		{Address: "10.64.0.4/30"},
	}
	got, err := allocateIP(server, peers)
	if err != nil || got != "10.64.0.8/32" {
		t.Fatal(got, err)
	}
	if _, err = allocateIP(server, []Peer{{Address: "10.64.0.0/16"}}); err == nil {
		t.Fatal("a fully routed server subnet has no free address")
	}
}

func TestImportGivesNewClientsUniqueNames(t *testing.T) {
	store, service, _ := fixture(t, "demo")
	server, _ := store.Server()
	peers, _ := store.Peers()
	peers[5].Name = "Imported 1"
	if err := store.SaveControl(server, peers); err != nil {
		t.Fatal(err)
	}
	_, pub, _ := newKeyPair()
	raw := "[Interface]\nPrivateKey = " + server.PrivateKey + "\nListenPort = 51820\nAddress = 10.64.0.1/24\n\n[Peer]\nPublicKey = " + pub + "\nAllowedIPs = 10.64.0.99/32\n"
	for i := range peers {
		peers[i].Enabled = false
	}
	if err := store.SaveControl(server, peers); err != nil {
		t.Fatal(err)
	}
	if err := service.Import(context.Background(), raw); err != nil {
		t.Fatal(err)
	}
	after, _ := store.Peers()
	seen := map[string]bool{}
	for _, p := range after {
		if seen[p.Name] {
			t.Fatal("duplicate client name", p.Name)
		}
		seen[p.Name] = true
	}
}

func TestServerProfileChangesDoNotTouchWireGuard(t *testing.T) {
	store, service, _ := fixture(t, "demo")
	engine := &measuredEngine{fail: true}
	service.engine = engine
	server, _ := store.Server()
	server.Name, server.DNS, server.Endpoint = "Renamed", "9.9.9.9", "new.example.com"
	if err := service.UpdateServer(context.Background(), server); err != nil || engine.applies != 0 {
		t.Fatal("client-profile settings must not need the running interface", err, engine.applies)
	}
	saved, _ := store.Server()
	if saved.Name != "Renamed" || saved.DNS != "9.9.9.9" || saved.Endpoint != "new.example.com" {
		t.Fatal("not saved")
	}
}
