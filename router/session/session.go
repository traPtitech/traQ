package session

import (
	"context"
	"net/http"
	"time"

	"github.com/gofrs/uuid"
	"github.com/labstack/echo/v5"

	"github.com/traPtitech/traQ/service/session"
)

// CookieName セッションクッキー名
const CookieName = "r_session"

var ErrSessionNotFound = session.ErrSessionNotFound

type Session = session.Session

type Store interface {
	GetSession(c *echo.Context) (Session, error)
	GetSessionByToken(ctx context.Context, token string) (Session, error)
	GetSessionsByUserID(ctx context.Context, userID uuid.UUID) ([]Session, error)
	RevokeSession(c *echo.Context) error
	RevokeSessionByRefID(ctx context.Context, refID uuid.UUID) error
	RevokeSessionsByUserID(ctx context.Context, userID uuid.UUID) error
	RenewSession(c *echo.Context, userID uuid.UUID) (Session, error)
	IssueSession(ctx context.Context, userID uuid.UUID, data map[string]interface{}) (Session, error)
}

type cookieStore struct {
	*session.Service
}

func NewStore(service *session.Service) Store {
	return &cookieStore{service}
}

func NewMemorySessionStore() Store {
	return NewStore(session.NewMemoryService())
}

func (s *cookieStore) GetSession(c *echo.Context) (Session, error) {
	cookie, err := c.Cookie(CookieName)
	if err != nil || cookie.Value == "" {
		return nil, nil
	}
	current, renewed, err := s.ResumeSession(c.Request().Context(), cookie.Value)
	if err != nil {
		return nil, err
	}
	if renewed {
		setCookie(c, cookie, current.Token())
	} else if current == nil {
		clearCookie(c, cookie)
	}
	return current, nil
}

func (s *cookieStore) RevokeSession(c *echo.Context) error {
	cookie, err := c.Cookie(CookieName)
	if err != nil || cookie.Value == "" {
		return nil
	}
	if err := s.RevokeSessionByToken(c.Request().Context(), cookie.Value); err != nil {
		return err
	}
	clearCookie(c, cookie)
	return nil
}

func (s *cookieStore) RenewSession(c *echo.Context, userID uuid.UUID) (Session, error) {
	cookie, err := c.Cookie(CookieName)
	if err != nil || cookie.Value == "" {
		cookie = &http.Cookie{}
	}
	next, err := s.Service.RenewSession(c.Request().Context(), cookie.Value, userID)
	if err != nil {
		return nil, err
	}
	setCookie(c, cookie, next.Token())
	return next, nil
}

func setCookie(c *echo.Context, cookie *http.Cookie, token string) {
	cookie.Name = CookieName
	cookie.Value = token
	cookie.Expires = time.Now().Add(session.Lifetime)
	cookie.MaxAge = int(session.Lifetime / time.Second)
	cookie.Path = "/"
	cookie.HttpOnly = true
	cookie.SameSite = http.SameSiteLaxMode
	c.SetCookie(cookie)
}

func clearCookie(c *echo.Context, cookie *http.Cookie) {
	cookie.Value = ""
	cookie.Expires = time.Unix(0, 0)
	cookie.MaxAge = -1
	c.SetCookie(cookie)
}
