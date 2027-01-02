package ogp

import (
	"context"
	"net/url"
	"time"

	"github.com/traPtitech/traQ/model"
)

const (
	DefaultCacheDuration         = 7 * 24 * time.Hour
	DefaultNegativeCacheDuration = 24 * time.Hour
)

// Usecase OGPサービス
type Usecase interface {
	// Shutdown OGPサービスを停止します
	Shutdown() error

	// GetMeta 指定したURLのメタタグをパースした結果を返します。
	// HTTP 通信と共有キャッシュ更新を伴うため、トランザクション外から呼び出します。
	//
	// 成功した場合、*model.Ogp、expiresAt、nil を返します。
	// URLに対応する情報が存在しない場合、nil、expiresAt、nilを返します。
	// 情報が存在する場合としない場合両方において expiresAt までキャッシュが可能です。
	//
	// 内部エラーが発生した場合、nil, 0, err を返します。
	GetMeta(ctx context.Context, url *url.URL) (ogp *model.Ogp, expiresAt time.Time, err error)

	// DeleteCache 指定したURLのキャッシュを削除します。
	DeleteCache(ctx context.Context, url *url.URL) error
}
