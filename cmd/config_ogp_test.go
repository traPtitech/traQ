package cmd

import (
	"strings"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
)

func TestOGPUserAgents(t *testing.T) {
	v := viper.New()
	v.SetConfigType("yaml")
	require.NoError(t, v.ReadConfig(strings.NewReader(`
ogp:
  userAgents:
    - host: X.COM
      value: ExampleBot/1.0
    - host: "*.X.COM"
      value: SubdomainBot
    - host: twitter.com
      value: OtherBot
  youtube:
    apiKey: test-key
`)))

	var c Config
	require.NoError(t, v.Unmarshal(&c))
	config := provideOGPConfig(&c)
	require.Equal(t, "test-key", config.YouTubeAPIKey)
	require.Equal(t, map[string]string{
		"x.com":       "ExampleBot/1.0",
		"*.x.com":     "SubdomainBot",
		"twitter.com": "OtherBot",
	}, config.UserAgents)
}
