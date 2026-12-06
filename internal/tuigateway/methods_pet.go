package tuigateway

import "sync"

// Official methods_session.py pet.cancel: stop an in-flight generate/hatch by
// token (idempotent). The cancelled set is also consulted by pet.generate /
// pet.hatch (later PRs).

var (
	petCancelMu  sync.Mutex
	petCancelled = map[string]struct{}{}
)

// PetCancelRequest is official _pet_cancel_request.
func PetCancelRequest(token string) {
	petCancelMu.Lock()
	petCancelled[token] = struct{}{}
	petCancelMu.Unlock()
}

// PetIsCancelled is official _pet_is_cancelled.
func PetIsCancelled(token string) bool {
	petCancelMu.Lock()
	defer petCancelMu.Unlock()
	_, ok := petCancelled[token]
	return ok
}

// PetCancelArm is official _pet_cancel_arm / _pet_cancel_release: clear the token.
func PetCancelArm(token string) {
	petCancelMu.Lock()
	delete(petCancelled, token)
	petCancelMu.Unlock()
}

func init() {
	Register("pet.cancel", func(c Conn, rid any, params map[string]any) any {
		if token := StrParam(params, "token", ""); token != "" {
			PetCancelRequest(token)
		}
		return OK(rid, map[string]any{"ok": true})
	})
}
