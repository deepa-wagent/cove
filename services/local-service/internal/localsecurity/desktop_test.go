package localsecurity

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestDesktopPairingLifecycle(t *testing.T) {
	now := time.Now()
	a := NewDesktopAccess(func() time.Time { return now })
	issue := func() (DesktopConnection, string) {
		t.Helper()
		info, code, err := a.Issue("Test")
		if err != nil {
			t.Fatal(err)
		}
		return info, code
	}
	_, expired := issue()
	now = now.Add(DesktopPairingTTL)
	if _, ok := a.Redeem(expired); ok {
		t.Fatal("expired code accepted")
	}
	pending, code := issue()
	a.Revoke(pending.ID)
	if _, ok := a.Redeem(code); ok {
		t.Fatal("revoked code accepted")
	}
	pair := func() (DesktopGrant, string) {
		t.Helper()
		info, code := issue()
		if _, ok := a.Authorize(code); ok {
			t.Fatal("code used as a bearer token")
		}
		token, ok := a.Redeem(code)
		if !ok {
			t.Fatal("pairing failed")
		}
		if _, ok := a.Redeem(code); ok {
			t.Fatal("code reused")
		}
		grant, ok := a.Authorize(token)
		if !ok || grant.ID != info.ID {
			t.Fatal("wrong grant")
		}
		return grant, token
	}
	first, token := pair()
	second, other := pair()
	a.Revoke(first.ID)
	if _, ok := a.Authorize(token); ok || first.Context.Err() == nil || second.Context.Err() != nil {
		t.Fatal("revocation not scoped")
	}
	now = now.Add(desktopGrantTTL)
	if _, ok := a.Authorize(other); ok || second.Context.Err() == nil || len(a.Connections()) != 0 {
		t.Fatal("expired access remained active")
	}
	for range maxDesktopConnections {
		issue()
	}
	if _, _, err := a.Issue("Excess"); !errors.Is(err, ErrDesktopLimit) {
		t.Fatal("connection limit ignored")
	}
}

func TestDesktopExpiryFollowsWallTimeDuringWork(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		access := NewDesktopAccess(func() time.Time {
			now := time.Now()
			if now.Sub(start) >= time.Second {
				return now.Add(desktopGrantTTL)
			}
			return now
		})
		checkExpiry := func(ttl time.Duration) {
			t.Helper()
			items := access.Connections()
			want := start.Round(0).Add(ttl)
			if len(items) != 1 || items[0].ExpiresAt != want {
				t.Fatal("expiry must be a wall-clock timestamp")
			}
		}
		info, code, err := access.Issue("Writer")
		if err != nil {
			t.Fatal(err)
		}
		defer access.Revoke(info.ID)
		checkExpiry(DesktopPairingTTL)
		token, ok := access.RedeemForConfirmation(code)
		if !ok {
			t.Fatal("could not start pairing")
		}
		checkExpiry(desktopConfirmationTTL)
		if !access.Confirm(token) {
			t.Fatal("could not confirm pairing")
		}
		checkExpiry(desktopGrantTTL)
		grant, ok := access.Authorize(token)
		if !ok {
			t.Fatal("could not authorize grant")
		}
		finish, ok := grant.Begin(t.Context())
		if !ok {
			t.Fatal("could not begin operation")
		}
		defer finish()
		synctest.Wait()
		// Simulate waking after the displayed expiry without a new API request.
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if grant.Context.Err() == nil {
			t.Fatal("in-flight work continued past the wall-clock deadline")
		}
	})
}

func TestDesktopGrantScopesAreImmutable(t *testing.T) {
	a := NewDesktopAccess(nil)
	requested := []string{"ocr"}
	info, code, err := a.Issue("Scanner", requested...)
	if err != nil {
		t.Fatal(err)
	}
	requested[0] = "search"
	info.Capabilities[0] = "image"
	a.Connections()[0].Capabilities[0] = "transcribe"
	token, ok := a.Redeem(code)
	if !ok {
		t.Fatal("pairing failed")
	}
	defer a.Revoke(info.ID)
	first, ok := a.Authorize(token)
	if !ok || len(first.Capabilities) != 1 || first.Capabilities[0] != "ocr" {
		t.Fatal("pairing privileges changed")
	}
	first.Capabilities[0] = "search"
	second, ok := a.Authorize(token)
	if !ok || second.Capabilities[0] != "ocr" {
		t.Fatal("request changed grant privileges")
	}
}

func TestDesktopGrantReuseAfterCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		access := NewDesktopAccess(nil)
		info, code, err := access.Issue("Test")
		if err != nil {
			t.Fatal(err)
		}
		defer access.Revoke(info.ID)
		token, ok := access.Redeem(code)
		if !ok {
			t.Fatal("pairing failed")
		}
		first, _ := access.Authorize(token)
		next, _ := access.Authorize(token)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		finish, ok := first.Begin(ctx)
		if !ok {
			t.Fatal("first request was not admitted")
		}
		if _, ok := next.Begin(t.Context()); ok {
			t.Fatal("concurrent operations on a grant")
		}

		cancel()
		wait := func(ctx context.Context) <-chan func() {
			result := make(chan func(), 1)
			go func() {
				release, _ := next.Begin(ctx)
				result <- release
			}()
			synctest.Wait()
			if len(result) != 0 {
				t.Fatal("did not wait for the canceled operation to finish")
			}
			return result
		}
		retry, stop := context.WithCancel(t.Context())
		abandoned := wait(retry)
		stop()
		synctest.Wait()
		if len(abandoned) == 0 || <-abandoned != nil {
			t.Fatal("canceled waiter was not released")
		}

		result := wait(t.Context())
		if _, ok := next.Begin(t.Context()); ok {
			t.Fatal("more than one waiting request")
		}
		finish()
		release := <-result
		if release == nil {
			t.Fatal("immediate retry failed")
		}
		defer release()
		if _, ok := first.Begin(t.Context()); ok {
			t.Fatal("retry did not hold the grant")
		}
	})
}

func TestDesktopGrantCleanupWaitIsBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		grant := DesktopGrant{Context: t.Context(), slot: &desktopSlot{}}
		ctx, cancel := context.WithCancel(t.Context())
		finish, _ := grant.Begin(ctx)
		cancel()
		start := time.Now()
		if _, ok := grant.Begin(t.Context()); ok || time.Since(start) != 2*time.Second {
			t.Fatal("expected bounded wait on slow cleanup")
		}
		finish()
		release, ok := grant.Begin(t.Context())
		if !ok {
			t.Fatal("grant unavailable after cleanup")
		}
		release()
	})
}

func TestDesktopRetryRacingSocketClose(t *testing.T) {
	for _, interrupted := range []bool{true, false} {
		synctest.Test(t, func(t *testing.T) {
			grant := DesktopGrant{Context: t.Context(), slot: &desktopSlot{}}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			finish, _ := grant.Begin(ctx)
			result := make(chan func(), 1)
			go func() {
				release, _ := grant.Begin(t.Context())
				result <- release
			}()
			synctest.Wait()
			if interrupted {
				cancel()
			}
			finish()
			cancel() // handlers release before canceling their own context on normal completion
			release := <-result
			if (release != nil) != interrupted {
				t.Fatalf("admission did not distinguish cancellation from overlap (interrupted=%v)", interrupted)
			}
			if release != nil {
				release()
			}
		})
	}
}

func TestDesktopProvisionalBearerLifecycle(t *testing.T) {
	now := time.Now()
	access := NewDesktopAccess(func() time.Time { return now })
	provision := func() (string, string) {
		t.Helper()
		info, code, err := access.Issue("Test", "ocr")
		if err != nil {
			t.Fatal(err)
		}
		if access.Confirm(code) || access.Disconnect(code) {
			t.Fatal("the single-use code was accepted as a bearer")
		}
		if items := access.Connections(); len(items) != 1 || !items[0].Pending || items[0].AwaitingConfirmation {
			t.Fatal("a fresh code must be available for pairing")
		}
		token, ok := access.RedeemForConfirmation(code)
		if !ok {
			t.Fatal("could not redeem a fresh code")
		}
		if _, ok := access.Redeem(code); ok {
			t.Fatal("replayed the code as a legacy redemption")
		}
		if _, ok := access.RedeemForConfirmation(token); ok {
			t.Fatal("accepted a provisional bearer as a pairing code")
		}
		if _, ok := access.Authorize(token); ok {
			t.Fatal("unconfirmed bearer got model access")
		}
		return info.ID, token
	}

	_, abandoned := provision()
	items := access.Connections()
	if len(items) != 1 || !items[0].Pending || !items[0].AwaitingConfirmation || !items[0].ExpiresAt.Equal(now.Add(30*time.Second)) {
		t.Fatal("abandoned exchanges must be pending for only 30 seconds")
	}
	now = now.Add(30 * time.Second)
	if access.Confirm(abandoned) || len(access.Connections()) != 0 {
		t.Fatal("abandoned exchange retained its connection slot")
	}
	id, revoked := provision()
	access.Revoke(id)
	if access.Confirm(revoked) {
		t.Fatal("confirmed after revocation from Settings")
	}
	_, canceled := provision()
	if !access.Disconnect(canceled) || access.Confirm(canceled) || len(access.Connections()) != 0 {
		t.Fatal("client could not discard a provisional token")
	}

	_, token := provision()
	now = now.Add(29 * time.Second)
	if !access.Confirm(token) {
		t.Fatal("valid confirmation rejected")
	}
	grant, ok := access.Authorize(token)
	if !ok || len(grant.Capabilities) != 1 || grant.Capabilities[0] != "ocr" {
		t.Fatal("confirmation lost the approved scope")
	}
	expires := now.Add(desktopGrantTTL)
	now = now.Add(time.Minute)
	if !access.Confirm(token) {
		t.Fatal("confirmation should be idempotent")
	}
	again, ok := access.Authorize(token)
	items = access.Connections()
	if !ok || len(items) != 1 || items[0].Pending || items[0].AwaitingConfirmation || !items[0].ExpiresAt.Equal(expires) || again.Context != grant.Context || again.slot != grant.slot {
		t.Fatal("retrying confirmation replaced or extended the original grant")
	}
	if !access.Disconnect(token) || grant.Context.Err() == nil {
		t.Fatal("disconnect did not invalidate the confirmed grant")
	}
}
