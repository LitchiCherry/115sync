package provider_test

import (
	"context"
	"testing"
	"time"

	"github.com/chenbin3625/OpenSync-fnOS/internal/provider"
)

func TestAdaptivePacerAIMDAndGlobalCooldown(t *testing.T) {
	p := provider.NewAdaptivePacer(4.0, 2)
	if got := p.CurrentQPS(); got != 4.0 {
		t.Fatalf("initial CurrentQPS = %v, want 4.0", got)
	}

	// Simulate 429 with explicit short Retry-After.
	applied := p.OnRateLimit(40 * time.Millisecond)
	if applied < 2*time.Second {
		// Default base cooldown is 2s; verify AIMD cut QPS in half and reduced concurrency.
		t.Fatalf("expected cooldown >= 2s, got %v", applied)
	}
	if got := p.CurrentQPS(); got != 2.0 {
		t.Fatalf("after 1st 429 CurrentQPS = %v, want 2.0", got)
	}
	if eff := p.EffectiveConcurrency(4); eff != 1 {
		t.Fatalf("EffectiveConcurrency during 429 = %d, want 1", eff)
	}
	if rem := p.CooldownRemaining(); rem <= 0 {
		t.Fatalf("expected positive CooldownRemaining, got %v", rem)
	}

	// Waiting with a shorter context deadline must respect global cooldown and cancel.
	shortCtx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if err := p.Wait(shortCtx); err == nil {
		t.Fatalf("expected Wait to block on global cooldown until context deadline")
	}

	// Simulate consecutive successes -> AIMD gentle recovery toward 4.0.
	for i := 0; i < 10; i++ {
		p.OnSuccess()
	}
	if got := p.CurrentQPS(); got <= 2.0 {
		t.Fatalf("expected CurrentQPS to recover above 2.0 after 10 successes, got %v", got)
	}
	if got := p.ConsecutiveRateLimits(); got != 0 {
		t.Fatalf("ConsecutiveRateLimits = %d, want 0 after successes", got)
	}

	// Verify account-level transfer slot cap.
	if err := p.AcquireTransferSlot(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := p.AcquireTransferSlot(context.Background()); err != nil {
		t.Fatal(err)
	}
	slotCtx, slotCancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer slotCancel()
	if err := p.AcquireTransferSlot(slotCtx); err == nil {
		t.Fatalf("expected 3rd transfer slot acquire to block when cap=2")
	}
	p.ReleaseTransferSlot()
	if err := p.AcquireTransferSlot(context.Background()); err != nil {
		t.Fatalf("expected slot acquire to succeed after release: %v", err)
	}
	p.ReleaseTransferSlot()
	p.ReleaseTransferSlot()
}
