package pd

import (
	"context"
	"errors"
	"testing"

	"pdab/internal/pd/pdtest"
)

func TestGetTeam(t *testing.T) {
	srv := pdtest.New(t, nil, pdtest.Teams())
	c, _, _ := newTestClient(t, srv)
	ctx := context.Background()

	if tm, err := c.GetTeam(ctx, "PTEAM01"); err != nil || tm.Name != "Ops" {
		t.Fatalf("found: %v %v", tm, err)
	}
	_, err := c.GetTeam(ctx, "PTEAMO1")
	want := "team not found: PTEAMO1 (HTTP 404, PD code 6001, request id fake-2)"
	if !errors.Is(err, ErrTeamNotFound) || !errors.Is(err, ErrNotFound) || err.Error() != want {
		t.Fatalf("not found: %v", err)
	}
	if _, err := c.GetTeam(ctx, "PTEAM-01"); !errors.Is(err, ErrInvalidID) {
		t.Fatalf("invalid: %v", err)
	}
	if n := len(srv.Requests()); n != 2 {
		t.Errorf("requests = %d, want 2", n)
	}
}

func TestGetTeamRetriesExhaustedIsNotNotFound(t *testing.T) {
	srv := pdtest.New(t, nil, pdtest.Teams())
	srv.Script("/teams/", pdtest.Repeat(pdtest.Response{Status: 503}))
	c, _, _ := newTestClient(t, srv)
	_, err := c.GetTeam(context.Background(), "PTEAM01")
	if !errors.Is(err, ErrRetriesExhausted) || errors.Is(err, ErrTeamNotFound) {
		t.Fatalf("err = %v", err)
	}
}
