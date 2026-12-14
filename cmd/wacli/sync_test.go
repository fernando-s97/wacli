package main

import (
	"strings"
	"testing"
	"time"
)

func TestSyncCommandExposesWebhookFlags(t *testing.T) {
	cmd := newSyncCmd(&rootFlags{})
	for _, name := range []string{"webhook", "webhook-secret", "webhook-secret-file", "webhook-allow-private", "webhook-events"} {
		if cmd.Flags().Lookup(name) == nil {
			t.Fatalf("missing --%s flag", name)
		}
	}
}

func TestSyncCommandWebhookEventsDefaultsToMessage(t *testing.T) {
	cmd := newSyncCmd(&rootFlags{})
	flag := cmd.Flags().Lookup("webhook-events")
	if flag == nil {
		t.Fatal("missing --webhook-events flag")
	}
	if flag.DefValue != "message" {
		t.Fatalf("--webhook-events default = %q, want \"message\"", flag.DefValue)
	}
}

func TestSyncCommandRejectsUnknownWebhookEvent(t *testing.T) {
	cmd := newSyncCmd(&rootFlags{})
	cmd.SetArgs([]string{"--webhook", "https://example.test/hook", "--webhook-events", "message,presence"})

	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "--webhook-events must be a comma-separated list of") {
		t.Fatalf("expected webhook-events validation error, got %v", err)
	}
}

func TestSyncCommandRequiresWebhookForEvents(t *testing.T) {
	cmd := newSyncCmd(&rootFlags{})
	cmd.SetArgs([]string{"--webhook-events", "receipt"})

	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "--webhook-events requires --webhook") {
		t.Fatalf("expected webhook-events validation error, got %v", err)
	}
}

func TestSyncCommandRequiresWebhookForSecret(t *testing.T) {
	cmd := newSyncCmd(&rootFlags{})
	cmd.SetArgs([]string{"--webhook-secret", "secret"})

	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "--webhook-secret requires --webhook") {
		t.Fatalf("expected webhook-secret validation error, got %v", err)
	}
}

func TestSyncCommandRejectsIneffectiveStaleThreshold(t *testing.T) {
	cmd := newSyncCmd(&rootFlags{})
	cmd.SetArgs([]string{"--stale-threshold", "2m20s"})

	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "--stale-threshold must be less than 2m20s") {
		t.Fatalf("expected stale-threshold validation error, got %v", err)
	}
}

func TestSyncCommandRejectsInvalidPresenceMode(t *testing.T) {
	cmd := newSyncCmd(&rootFlags{})
	cmd.SetArgs([]string{"--presence-mode", "loud"})

	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "--presence-mode must be one of: normal, quiet") {
		t.Fatalf("expected presence-mode validation error, got %v", err)
	}
}

func TestSyncCommandChannelRefreshIntervalDefaultsOff(t *testing.T) {
	flag := newSyncCmd(&rootFlags{}).Flags().Lookup("refresh-channels-interval")
	if flag == nil {
		t.Fatal("missing --refresh-channels-interval flag")
	}
	if flag.DefValue != "0s" {
		t.Fatalf("--refresh-channels-interval default = %q, want \"0s\"", flag.DefValue)
	}
}

func TestSyncCommandValidatesChannelRefreshInterval(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"too short", []string{"--refresh-channels", "--refresh-channels-interval", "30s"}, "--refresh-channels-interval must be at least 1m0s, got 30s"},
		{"negative", []string{"--refresh-channels", "--refresh-channels-interval", "-5m"}, "--refresh-channels-interval must be at least 1m0s, got -5m0s"},
		{"needs refresh-channels", []string{"--refresh-channels-interval", "5m"}, "--refresh-channels-interval requires --refresh-channels"},
		{"needs follow with --once", []string{"--once", "--refresh-channels", "--refresh-channels-interval", "5m"}, "--refresh-channels-interval requires follow mode"},
		{"needs follow with --follow=false", []string{"--follow=false", "--refresh-channels", "--refresh-channels-interval", "5m"}, "--refresh-channels-interval requires follow mode"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := newSyncCmd(&rootFlags{})
			cmd.SetArgs(tc.args)
			err := cmd.Execute()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

func TestValidateRefreshChannelsIntervalAcceptsFollowRefresh(t *testing.T) {
	for _, interval := range []time.Duration{0, time.Minute, time.Hour} {
		if err := validateRefreshChannelsInterval(interval, true, false); err != nil {
			t.Fatalf("interval %s: %v", interval, err)
		}
	}
	if err := validateRefreshChannelsInterval(0, false, true); err != nil {
		t.Fatalf("interval 0 must never be rejected: %v", err)
	}
}
