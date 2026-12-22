package vault

import (
	"context"
	"errors"
	"time"

	"starvault/core/domain"
	"starvault/core/github"
	"starvault/core/platform"
)

// The optional GitHub token (ADR-008, spec §3.5). The token itself is only
// ever in the system's secret store and in the GitHub client's memory. What
// GitHub said about it (whose it is, when it expires) is in settings.json.

// Token states.
const (
	TokenNone = "none"
	TokenOK   = "ok"
	// TokenStopped: GitHub no longer accepts it. StarVault carries on
	// without it.
	TokenStopped = "stopped"
	// TokenUnreadable: the system's secret store didn't hand it over.
	TokenUnreadable = "unreadable"
)

// Token notices, each shown once.
const (
	NoticeOffer    = "offer"
	NoticeExpiring = "expiring"
	NoticeStopped  = "stopped"
)

// TokenState is what the window shows about the token. It never holds it.
type TokenState struct {
	Status string           `json:"status"`
	Info   github.TokenInfo `json:"info"`
	// SessionOnly is set when this computer has nowhere safe to keep the
	// token, so it lasts until StarVault quits.
	SessionOnly bool `json:"sessionOnly"`
	// Notice is what the window should say once, if anything.
	Notice string `json:"notice"`
}

// tokenRecord is the token's entry in settings.json.
type tokenRecord struct {
	github.TokenInfo
	Status string `json:"status,omitempty"` // "" for ok
	// Seen is the notice the user dismissed.
	Seen string `json:"seen,omitempty"`

	sessionOnly bool
}

func (r *tokenRecord) status() string {
	switch {
	case r == nil:
		return TokenNone
	case r.Status == "":
		return TokenOK
	}
	return r.Status
}

// LoadToken starts using the stored token, if there is one. Reading the
// system's store can take a while, or ask the user something, so it runs on
// its own; star lists wait a moment for it, because an answer to an
// anonymous request can't be reused for one with a token.
func (s *Service) LoadToken() {
	loaded := make(chan struct{})
	s.mu.Lock()
	s.tokenLoaded, s.tokenSince = loaded, time.Now()
	s.mu.Unlock()
	s.cfg.GitHub.OnTokenRejected(s.tokenRejected)
	go func() {
		defer func() {
			close(loaded)
			s.tokenChanged()
		}()
		rec := s.readSettings().Token
		if rec == nil {
			return
		}
		if !rec.ExpiresAt.IsZero() && !s.cfg.Now().Before(rec.ExpiresAt) {
			rec.Status = TokenStopped
		}
		if rec.Status == TokenUnreadable {
			rec.Status = ""
		}
		token, err := s.cfg.Secrets.Get()
		switch {
		case errors.Is(err, platform.ErrNoSecret):
			// Deleted in the system's own window: there's no token.
			s.saveToken(nil)
			return
		case err != nil:
			rec.Status = TokenUnreadable
			s.saveToken(rec)
			return
		}
		s.mu.Lock()
		replaced := s.token != nil
		s.mu.Unlock()
		if replaced {
			return // a new one was added while the store was read
		}
		if rec.Status == TokenStopped {
			// GitHub refused it before. That can have been GitHub's mistake.
			info, prob := s.cfg.GitHub.CheckToken(context.Background(), token)
			if prob != nil {
				s.saveToken(rec)
				return
			}
			rec = &tokenRecord{TokenInfo: info}
		}
		s.cfg.GitHub.SetToken(token)
		s.saveToken(rec)
	}()
}

// tokenWait is how long star lists wait for the stored token at launch.
const tokenWait = 10 * time.Second

func (s *Service) tokenPending() bool {
	s.mu.Lock()
	loaded, since := s.tokenLoaded, s.tokenSince
	s.mu.Unlock()
	if loaded == nil || time.Since(since) > tokenWait {
		return false
	}
	select {
	case <-loaded:
		return false
	default:
		return true
	}
}

// saveToken records what's known about the token, in memory and, unless it
// lasts for this session only, in settings.json.
func (s *Service) saveToken(rec *tokenRecord) {
	s.log.Info("token", "status", rec.status()) // never the token
	s.mu.Lock()
	s.token = rec
	s.mu.Unlock()
	_ = s.updateSettings(func(st *settings) {
		st.Token = nil
		if rec != nil && !rec.sessionOnly {
			r := *rec
			st.Token = &r
		}
	})
}

// tokenChanged reads the star lists again with the new limit, and tells the
// window.
func (s *Service) tokenChanged() {
	v, prob := s.vault()
	if prob != nil {
		return
	}
	v.clearProblem(domain.CodeRateLimited)
	srcs, _ := v.db.Sources(v.ctx)
	v.mu.Lock()
	for _, src := range srcs {
		if at, ok := v.listAt[src.ID]; ok && !at.IsZero() {
			v.listAt[src.ID] = time.Time{}
		}
	}
	v.mu.Unlock()
	rev, _ := v.db.Revision(v.ctx)
	s.changed(rev)
	v.kick()
}

// tokenRejected runs when GitHub refuses the token in use.
func (s *Service) tokenRejected() {
	s.mu.Lock()
	rec := s.token
	s.mu.Unlock()
	if rec == nil {
		return
	}
	r := *rec
	r.Status, r.Seen = TokenStopped, ""
	s.saveToken(&r)
	go s.tokenChanged()
}

// Token returns what's known about the GitHub token.
func (s *Service) Token() TokenState {
	s.mu.Lock()
	rec := s.token
	s.mu.Unlock()
	st := TokenState{Status: rec.status()}
	if rec == nil {
		return st
	}
	st.Info, st.SessionOnly = rec.TokenInfo, rec.sessionOnly
	switch {
	case st.Status == TokenStopped && rec.Seen != NoticeStopped:
		st.Notice = NoticeStopped
	case st.Status == TokenOK && rec.Seen != NoticeExpiring && !rec.ExpiresAt.IsZero() &&
		rec.ExpiresAt.Sub(s.cfg.Now()) <= domain.TokenExpiresSoon:
		st.Notice = NoticeExpiring
	}
	return st
}

// tokenOffer decides whether to offer a token: once, to someone without
// one, when their star lists are long enough for it to help.
func (s *Service) tokenOffer(st TokenState, stars int) TokenState {
	if st.Status == TokenNone && stars > domain.TokenOfferStars && !s.readSettings().TokenOfferSeen {
		st.Notice = NoticeOffer
	}
	return st
}

// SetToken checks a token with GitHub, keeps it in the system's secret
// store and starts using it.
func (s *Service) SetToken(ctx context.Context, text string) (TokenState, *domain.Problem) {
	info, prob := s.cfg.GitHub.CheckToken(ctx, text)
	if prob != nil {
		return s.Token(), prob
	}
	token, _ := github.CleanToken(text)
	rec := &tokenRecord{TokenInfo: info}
	if err := s.cfg.Secrets.Set(token); err != nil {
		// No fallback to a file: it lasts for this session.
		rec.sessionOnly = true
	}
	s.cfg.GitHub.SetToken(token)
	s.cfg.GitHub.OnTokenRejected(s.tokenRejected)
	s.saveToken(rec)
	s.tokenChanged()
	return s.Token(), nil
}

// RemoveToken stops using the token and deletes it from this computer.
// GitHub still accepts it until it's revoked there.
func (s *Service) RemoveToken() *domain.Problem {
	s.mu.Lock()
	rec := s.token
	s.mu.Unlock()
	s.cfg.GitHub.SetToken("")
	err := s.cfg.Secrets.Delete()
	s.saveToken(nil)
	s.tokenChanged()
	if err != nil && (rec == nil || !rec.sessionOnly) {
		return domain.NewProblem(domain.CodeInternal, domain.ScopeInput,
			"StarVault no longer uses the token, but couldn't delete it from "+platform.SecretStoreName()+". You can delete it there.", err.Error())
	}
	return nil
}

// DismissTokenNotice records that the user saw a notice about the token.
func (s *Service) DismissTokenNotice(notice string) {
	if notice == NoticeOffer {
		_ = s.updateSettings(func(st *settings) { st.TokenOfferSeen = true })
	} else {
		s.mu.Lock()
		rec := s.token
		s.mu.Unlock()
		if rec != nil {
			r := *rec
			r.Seen = notice
			s.saveToken(&r)
		}
	}
	if v, prob := s.vault(); prob == nil {
		rev, _ := v.db.Revision(v.ctx)
		s.changed(rev)
	}
}
