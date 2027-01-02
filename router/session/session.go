package session

import (
	"errors"
	"net/http"
	"time"

	"github.com/gofrs/uuid"
	"github.com/labstack/echo/v5"

	"github.com/traPtitech/traQ/service/session"
)

// CookieName セッションクッキー名
const CookieName = "r_session"

// 一つのリクエスト内でミドルウェアが更新したトークンを後続の処理でも使う。
const tokenKey = "session_token"

func token(c *echo.Context) string {
	if v, ok := c.Get(tokenKey).(string); ok {
		return v
	}
	cookie, err := c.Cookie(CookieName)
	if err != nil {
		return ""
	}
	return cookie.Value
}

func Get(c *echo.Context, s *session.Usecase) (*session.Session, error) {
	t := token(c)
	if t == "" {
		return nil, nil
	}
	current, renewed, err := s.ResumeSession(c.Request().Context(), t)
	if errors.Is(err, session.ErrSessionNotFound) {
		// 並行リクエストが発行した新しい Cookie を消さず、このリクエストでは旧トークンを使わない。
		c.Set(tokenKey, "")
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if renewed {
		setCookie(c, current.Token())
	} else if current == nil {
		Clear(c)
	}
	return current, nil
}

func Renew(c *echo.Context, s *session.Usecase, userID uuid.UUID) error {
	next, err := s.Login(c.Request().Context(), token(c), userID)
	if err != nil {
		return err
	}
	setCookie(c, next.Token())
	return nil
}

// Logout は明示的なログアウトなので、旧トークンが既に失効していても Cookie を削除する。
func Logout(c *echo.Context, s *session.Usecase, all bool) error {
	t := token(c)
	if t == "" {
		return nil
	}
	if err := s.Logout(c.Request().Context(), t, all); err != nil {
		return err
	}
	Clear(c)
	return nil
}

func setCookie(c *echo.Context, token string) {
	c.Set(tokenKey, token)
	cookie := &http.Cookie{}
	cookie.Name = CookieName
	cookie.Value = token
	cookie.Expires = time.Now().Add(session.Lifetime)
	cookie.MaxAge = int(session.Lifetime / time.Second)
	cookie.Path = "/"
	cookie.HttpOnly = true
	cookie.SameSite = http.SameSiteLaxMode
	c.SetCookie(cookie)
}

func Clear(c *echo.Context) {
	c.Set(tokenKey, "")
	c.SetCookie(&http.Cookie{Name: CookieName, Path: "/", Expires: time.Unix(0, 0), MaxAge: -1})
}
