package client

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/piplupflipper/vi-imitation/internal/protocol"
	"github.com/piplupflipper/vi-imitation/internal/term"
)

// suspendTerm は、シェルの背面へ移せる偽の端末である。Suspend は errs の先頭を返す。
type suspendTerm struct {
	*fakeTerm
	errs []error
}

func (s *suspendTerm) Suspend() error {
	err := s.errs[0]
	s.errs = s.errs[1:]
	return err
}

// client は、背面へ移せる端末なら suspend を宣言し、TerminalSuspend を受けたら端末を止め、続いたか止まれなかった理由を返す。
//
// req: FR-453, FR-454
func TestSuspend(t *testing.T) {
	if fs := Features(newFakeTerm()); slices.Contains(fs, protocol.FeatureSuspend) {
		t.Errorf("背面へ移せない端末の Features = %v", fs)
	}
	tm := &suspendTerm{fakeTerm: newFakeTerm(), errs: []error{nil, term.ErrNoJobControl, term.ErrNotHeld, errors.New("boom")}}
	c, s := protocol.Pipe()
	done := runClient(tm, c)
	hello, err := s.Recv()
	if err != nil {
		t.Fatal(err)
	}
	if h, ok := hello.(protocol.Hello); !ok || !h.HasFeature(protocol.FeatureSuspend) {
		t.Errorf("Hello = %+v, want suspend の宣言", hello)
	}
	for i, want := range []string{"", "シェルがありません", "子プロセス", "boom"} {
		id := uint64(i + 1)
		if err := s.Send(protocol.TerminalSuspend{ID: id}); err != nil {
			t.Fatal(err)
		}
		r, _ := recvUntil[protocol.TerminalSuspended](t, s)
		if r.ID != id || (want == "") != (r.Err == "") || !strings.Contains(r.Err, want) {
			t.Errorf("%d 回目の返事 = %+v, want 理由 %q", id, r, want)
		}
	}
	_ = s.Send(protocol.Exit{})
	_ = s.Close()
	close(tm.in)
	if err := <-done; err != nil {
		t.Errorf("Run = %v", err)
	}
}
