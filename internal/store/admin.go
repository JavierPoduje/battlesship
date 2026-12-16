package store

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/JavierPoduje/battlesship/internal/store/db"
)

// Report is an open complaint about a player.
type Report struct {
	ID       int64
	Reporter string // callsign; empty when the reporter was deleted
	Target   string
	Reason   string
	Created  time.Time
}

// MakeAdminByHandle grants admin to a live account. Run from the
// `battlesship make-admin NAME` command; there is no in-game way to do it.
func (s *Postgres) MakeAdminByHandle(ctx context.Context, handle string) (bool, error) {
	n, err := s.q.MakeAdmin(ctx, handle)
	return n == 1, err
}

// IsAdmin reports whether an account may run admin commands. A banned or
// deleted account never may.
func (s *Postgres) IsAdmin(ctx context.Context, id string) (bool, error) {
	ok, err := s.q.IsAdmin(ctx, uid(id))
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return ok, err
}

// SetBanned bans or unbans a callsign and returns its account id. A banned
// account can no longer sign in by key, GitHub or browser session.
func (s *Postgres) SetBanned(ctx context.Context, handle string, banned bool) (string, error) {
	id, err := s.q.SetBanned(ctx, db.SetBannedParams{Handle: handle, Banned: banned})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	s.dropLeaderboards()
	return id.String(), nil
}

// AccountID finds an account by callsign.
func (s *Postgres) AccountID(ctx context.Context, handle string) (string, error) {
	r, err := s.q.AccountByHandle(ctx, handle)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	return r.ID.String(), nil
}

// FileReport records a complaint by reporter (an account id) about a callsign.
func (s *Postgres) FileReport(ctx context.Context, reporter, target, reason string) error {
	t, err := s.AccountID(ctx, target)
	if err != nil {
		return err
	}
	return s.q.InsertReport(ctx, db.InsertReportParams{Reporter: uid(reporter), TargetAccount: uid(t), Reason: reason})
}

// OpenReports lists unresolved reports, oldest first.
func (s *Postgres) OpenReports(ctx context.Context) ([]Report, error) {
	rows, err := s.q.OpenReports(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Report, len(rows))
	for i, r := range rows {
		out[i] = Report{ID: r.ID, Reporter: r.Reporter, Target: r.Target, Reason: r.Reason, Created: r.CreatedAt.Time}
	}
	return out, nil
}

// ResolveReport closes a report.
func (s *Postgres) ResolveReport(ctx context.Context, id int64) error {
	n, err := s.q.ResolveReport(ctx, id)
	if err == nil && n == 0 {
		return ErrNotFound
	}
	return err
}

// The Memory twins.

// MakeAdmin grants admin rights (tests and local development; production
// sets accounts.is_admin in the database).
func (m *Memory) MakeAdmin(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.admins == nil {
		m.admins = map[string]bool{}
	}
	m.admins[id] = true
}

// IsAdmin reports whether an account may run admin commands.
func (m *Memory) IsAdmin(_ context.Context, id string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.admins[id] && !m.banned[id], nil
}

func (m *Memory) idLocked(handle string) (string, bool) {
	for _, a := range m.accounts {
		if strings.EqualFold(a.Handle, handle) {
			return a.ID, true
		}
	}
	return "", false
}

// SetBanned bans or unbans a callsign.
func (m *Memory) SetBanned(_ context.Context, handle string, banned bool) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id, ok := m.idLocked(handle)
	if !ok {
		return "", ErrNotFound
	}
	if m.banned == nil {
		m.banned = map[string]bool{}
	}
	m.banned[id] = banned
	return id, nil
}

// AccountID finds an account by callsign.
func (m *Memory) AccountID(_ context.Context, handle string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id, ok := m.idLocked(handle)
	if !ok {
		return "", ErrNotFound
	}
	return id, nil
}

// FileReport records a complaint.
func (m *Memory) FileReport(_ context.Context, reporter, target, reason string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.idLocked(target)
	if !ok {
		return ErrNotFound
	}
	r := Report{ID: int64(len(m.reports) + 1), Target: m.accounts[t].Handle, Reason: reason, Created: time.Now()}
	if a, ok := m.accounts[reporter]; ok {
		r.Reporter = a.Handle
	}
	m.reports = append(m.reports, &memReport{Report: r})
	return nil
}

type memReport struct {
	Report
	resolved bool
}

// OpenReports lists unresolved reports, oldest first.
func (m *Memory) OpenReports(context.Context) ([]Report, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Report{}
	for _, r := range m.reports {
		if !r.resolved {
			out = append(out, r.Report)
		}
	}
	return out, nil
}

// ResolveReport closes a report.
func (m *Memory) ResolveReport(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := slices.IndexFunc(m.reports, func(r *memReport) bool { return r.ID == id && !r.resolved })
	if i < 0 {
		return ErrNotFound
	}
	m.reports[i].resolved = true
	return nil
}
