package session

import (
	"bytes"
	"context"
	"encoding/gob"
	"net/http"
	"sync"
	"time"

	"github.com/gofrs/uuid"
	"github.com/labstack/echo/v5"
	"github.com/motoki317/sc"
	"gorm.io/gorm"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/utils/random"
)

func init() {
	gob.Register(map[string]interface{}{})
}

type session struct {
	t         string
	refID     uuid.UUID
	userID    uuid.UUID
	createdAt time.Time

	db   *gorm.DB
	data map[string]interface{}
	sync.Mutex
}

func newSession(db *gorm.DB, t string, refID uuid.UUID, userID uuid.UUID, createdAt time.Time, data map[string]interface{}) *session {
	return &session{
		t:         t,
		refID:     refID,
		userID:    userID,
		createdAt: createdAt,
		db:        db,
		data:      data,
	}
}

func (s *session) Token() string {
	return s.t
}

func (s *session) RefID() uuid.UUID {
	return s.refID
}

func (s *session) UserID() uuid.UUID {
	return s.userID
}

func (s *session) CreatedAt() time.Time {
	return s.createdAt
}

func (s *session) LoggedIn() bool {
	return s.userID != uuid.Nil
}

func (s *session) Get(_ context.Context, key string) (interface{}, error) {
	s.Lock()
	defer s.Unlock()
	v := s.data[key]
	return v, nil
}

func (s *session) Set(ctx context.Context, key string, value interface{}) error {
	s.Lock()
	defer s.Unlock()
	s.data[key] = value
	return s.save(ctx)
}

func (s *session) Delete(ctx context.Context, key string) error {
	s.Lock()
	defer s.Unlock()
	delete(s.data, key)
	return s.save(ctx)
}

func (s *session) Expired() bool {
	return time.Since(s.createdAt) > time.Duration(sessionMaxAge)*time.Second
}

func (s *session) Refreshable() bool {
	return time.Since(s.createdAt) <= time.Duration(sessionMaxAge+sessionKeepAge)*time.Second
}

func (s *session) save(ctx context.Context) error {
	var buf bytes.Buffer
	if err := gob.NewEncoder(&buf).Encode(s.data); err != nil {
		panic(err) // gobにdataの中身の構造体が登録されていない
	}
	return s.db.WithContext(ctx).Model(&model.SessionRecord{Token: s.t}).Update("data", buf.Bytes()).Error
}

type sessionStore struct {
	db     *gorm.DB
	cache  *sc.Cache[string, Session]
	secure bool
}

func NewGormStore(db *gorm.DB, secure bool) Store {
	ss := &sessionStore{db: db, secure: secure}
	ss.cache = sc.NewMust(ss.getSessionByToken, 24*time.Hour, 24*time.Hour, sc.WithLRUBackend(cacheSize))
	return ss
}

func (ss *sessionStore) GetSession(c *echo.Context) (Session, error) {
	var token string
	cookie, err := c.Cookie(CookieName)
	if err == nil {
		token = cookie.Value
	}

	var s Session
	if len(token) > 0 {
		s, err = ss.GetSessionByToken(c.Request().Context(), token)
		if err != nil && err != ErrSessionNotFound {
			return nil, err
		}
	}

	if s != nil {
		if !s.Expired() {
			return s, nil
		}
		if s.Refreshable() {
			return ss.RenewSession(c, s.UserID())
		}
	}

	return nil, ss.RevokeSession(c)
}

func (ss *sessionStore) GetSessionByToken(ctx context.Context, token string) (Session, error) {
	if len(token) == 0 {
		return nil, ErrSessionNotFound
	}
	return ss.cache.Get(ctx, token)
}

func (ss *sessionStore) getSessionByToken(ctx context.Context, token string) (Session, error) {
	var r model.SessionRecord
	err := ss.db.WithContext(ctx).First(&r, &model.SessionRecord{Token: token}).Error
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, ErrSessionNotFound
		}
		return nil, err
	}

	data, err := r.GetData()
	if err != nil {
		return nil, err
	}
	return newSession(ss.db, r.Token, r.ReferenceID, r.UserID, r.Created, data), nil
}

func (ss *sessionStore) GetSessionsByUserID(ctx context.Context, userID uuid.UUID) ([]Session, error) {
	if userID == uuid.Nil {
		return []Session{}, nil
	}

	var records []*model.SessionRecord
	if err := ss.db.WithContext(ctx).Find(&records, &model.SessionRecord{UserID: userID}).Error; err != nil {
		return nil, err
	}

	result := make([]Session, 0, len(records))
	for _, r := range records {
		data, err := r.GetData()
		if err != nil {
			return nil, err
		}
		s := newSession(ss.db, r.Token, r.ReferenceID, r.UserID, r.Created, data)
		if s.Refreshable() {
			result = append(result, s)
		}
	}
	return result, nil
}

func (ss *sessionStore) RevokeSession(c *echo.Context) error {
	cookie, err := c.Cookie(CookieName)
	if err != nil {
		return nil
	}
	if len(cookie.Value) == 0 {
		return nil
	}

	if err := ss.db.WithContext(c.Request().Context()).Delete(&model.SessionRecord{Token: cookie.Value}).Error; err != nil {
		return err
	}
	ss.cache.Forget(cookie.Value)

	cookie.Value = ""
	cookie.Expires = time.Unix(0, 0)
	cookie.MaxAge = -1
	cookie.Secure = ss.secure
	c.SetCookie(cookie)
	return nil
}

func (ss *sessionStore) RevokeSessionByRefID(ctx context.Context, refID uuid.UUID) error {
	if refID == uuid.Nil {
		return nil
	}

	var r model.SessionRecord
	if err := ss.db.WithContext(ctx).First(&r, &model.SessionRecord{ReferenceID: refID}).Error; err != nil {
		if gorm.ErrRecordNotFound == err {
			return nil
		}
		return err
	}
	if err := ss.db.WithContext(ctx).Delete(&model.SessionRecord{Token: r.Token}).Error; err != nil {
		return err
	}
	ss.cache.Forget(r.Token)

	return nil
}

func (ss *sessionStore) RevokeSessionsByUserID(ctx context.Context, userID uuid.UUID) error {
	if userID == uuid.Nil {
		return nil
	}

	var rs []*model.SessionRecord
	if err := ss.db.WithContext(ctx).Find(&rs, &model.SessionRecord{UserID: userID}).Error; err != nil {
		return err
	}
	if err := ss.db.WithContext(ctx).Delete(&model.SessionRecord{}, "user_id = ?", userID).Error; err != nil {
		return err
	}

	for _, r := range rs {
		ss.cache.Forget(r.Token)
	}
	return nil
}

func (ss *sessionStore) RenewSession(c *echo.Context, userID uuid.UUID) (Session, error) {
	ctx := c.Request().Context()
	cookie, _ := c.Cookie(CookieName)
	if cookie != nil && len(cookie.Value) > 0 {
		if err := ss.db.WithContext(ctx).Delete(&model.SessionRecord{Token: cookie.Value}).Error; err != nil {
			return nil, err
		}
		ss.cache.Forget(cookie.Value)
	} else {
		cookie = &http.Cookie{}
	}

	s, err := ss.IssueSession(ctx, userID, nil)
	if err != nil {
		return nil, err
	}

	cookie.Name = CookieName
	cookie.Value = s.Token()
	cookie.Expires = time.Now().Add(time.Duration(sessionMaxAge+sessionKeepAge) * time.Second)
	cookie.MaxAge = sessionMaxAge + sessionKeepAge
	cookie.Path = "/"
	cookie.HttpOnly = true
	cookie.SameSite = http.SameSiteLaxMode
	cookie.Secure = ss.secure
	c.SetCookie(cookie)

	return s, nil
}

func (ss *sessionStore) IssueSession(ctx context.Context, userID uuid.UUID, data map[string]interface{}) (Session, error) {
	if data == nil {
		data = map[string]interface{}{}
	}

	s := &model.SessionRecord{
		Token:       random.SecureAlphaNumeric(50),
		ReferenceID: uuid.Must(uuid.NewV7()),
		UserID:      userID,
		Created:     time.Now(),
	}
	s.SetData(data)

	if err := ss.db.WithContext(ctx).Create(s).Error; err != nil {
		return nil, err
	}
	return newSession(ss.db, s.Token, s.ReferenceID, s.UserID, s.Created, data), nil
}
