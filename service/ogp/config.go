// Package ogp はリンクプレビュー用のメタデータを取得する。
package ogp

// Config OGP取得設定
type Config struct {
	// YouTubeAPIKey YouTube Data APIのAPIキー（未設定の場合はHTMLからOGPを取得する）
	YouTubeAPIKey string
}
