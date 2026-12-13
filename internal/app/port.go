package app

import (
	"context"
	"errors"
	"os/exec"
)

// Add only missing permissions. Old rules may be owned by the administrator.
func (s *Service) changePort(ctx context.Context, old, next Server, peers []Peer) error {
	f, e := detectFirewall(ctx, command, exec.LookPath)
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
