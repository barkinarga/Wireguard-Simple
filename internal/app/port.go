package app

import (
	"context"
	"errors"
	"os"
	"os/exec"
)

// UFW locks /run and rewrites /etc/ufw, which the panel's service sandbox keeps
// read-only. Ask systemd to run only that tool outside the sandbox instead of
// granting the web-facing process write access to the firewall configuration.
func hostRunner(run firewallRunner, systemd bool) firewallRunner {
	return func(ctx context.Context, name string, args []string, input string) ([]byte, error) {
		if systemd && name == "ufw" {
			args = append([]string{"--quiet", "--wait", "--pipe", "--collect", "--setenv=LC_ALL=C", "--", name}, args...)
			name = "systemd-run"
		}
		return run(ctx, name, args, input)
	}
}

// Add only missing permissions. Old rules may be owned by the administrator.
func (s *Service) changePort(ctx context.Context, old, next Server, peers []Peer) error {
	_, delegate := exec.LookPath("systemd-run")
	_, booted := os.Stat("/run/systemd/system")
	f, e := detectFirewall(ctx, hostRunner(command, delegate == nil && booted == nil), exec.LookPath)
	if e != nil {
		return e
	}
	if f.kind != "none" {
		rules, e := readFirewallRules(ctx, command)
		if e != nil {
			return e
		}
		managed, e := inspectManagedInternetRules(rules, f.kind)
		if e != nil || !managed {
			return errors.New("External firewall: configure the port during maintenance")
		}
		routes, e := command(ctx, "ip", []string{"-j", "-4", "route", "show", "default"}, "")
		if e != nil {
			return e
		}
		uplink, e := internetUplink(routes, next.Interface)
		if e != nil {
			return e
		}
		if e = f.configure(ctx, next, uplink, 0, false); e != nil {
			return errors.Join(e, f.rollback(context.WithoutCancel(ctx)))
		}
	}
	if e = s.applyControl(ctx, old, peers, next, peers); e != nil {
		return errors.Join(e, f.rollback(context.WithoutCancel(ctx)))
	}
	s.Event("warning", "server.port", "UDP port changed. Review old firewall permissions, provider rules and client profiles.")
	return nil
}
