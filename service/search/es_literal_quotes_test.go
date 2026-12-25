package search

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/elastic/go-elasticsearch/v8"
	"github.com/gofrs/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/traPtitech/traQ/utils/optional"
)

func TestEscapeQuotedParentheses(t *testing.T) {
	t.Parallel()

	tests := []struct {
		query string
		want  string
	}{
		{`"前" (後)`, `"前" (後)`},
		{`("a+b (test)" | "a*b")`, `("a+b \(test\)" | "a*b")`},
		{`"C:\tmp\\"`, `"C:\tmp\\"`},
		{`"\(a\) + \*"`, `"\(a\) + \*"`},
		{`"\\(a\\)"`, `"\\\(a\\\)"`},
		{`("a)" | "(b")`, `("a\)" | "\(b")`},
		{`"a\"(b)" (c)`, `"a\"\(b\)" (c)`},
		{`\"(a) "b(c)"`, `\"(a) "b\(c\)"`},
		{`"a" "(b | c)`, `"a" "(b | c)`},
		{"\\\"word", "\\\"word"},
	}
	for _, test := range tests {
		t.Run(test.query, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, test.want, escapeQuotedParentheses(test.query))
		})
	}
}

func TestESEngineDoLiteralQuotes(t *testing.T) {
	t.Parallel()

	channelID := uuid.Must(uuid.NewV4())
	for _, test := range []struct {
		name, word, wantWord string
	}{
		{name: "ordinary search syntax", word: "foo~1 | bar*", wantWord: "foo~1 | bar*"},
		{name: "quoted text", word: `"a  b"~1`, wantWord: `"a  b"~1`},
		{name: "parentheses in phrases", word: `("a)" | "\(b")`, wantWord: `("a\)" | "\(b")`},
		{name: "empty quotes", word: `""`, wantWord: `""`},
		{name: "unmatched quote", word: `"foo`, wantWord: `"foo`},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			var requestBody []byte
			client, err := elasticsearch.NewClient(elasticsearch.Config{
				Transport: searchTestTransport(func(req *http.Request) (*http.Response, error) {
					var err error
					requestBody, err = io.ReadAll(req.Body)
					if err != nil {
						return nil, err
					}
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"X-Elastic-Product": []string{"Elasticsearch"}},
						Body:       io.NopCloser(strings.NewReader("{\"hits\":{\"total\":{\"value\":0},\"hits\":[]}}")),
					}, nil
				}),
			})
			require.NoError(t, err)
			engine := &esEngine{client: client, mm: &searchTestMessageManager{}, l: zap.NewNop()}
			_, err = engine.Do(t.Context(), &Query{Word: optional.From(test.word), In: optional.From(channelID)})
			require.NoError(t, err)
			var body struct {
				Query struct {
					Bool struct {
						Must []struct {
							Text *simpleQueryString `json:"simple_query_string"`
							Term termQuery          `json:"term"`
						} `json:"must"`
					} `json:"bool"`
				} `json:"query"`
			}
			require.NoError(t, json.Unmarshal(requestBody, &body))
			must := body.Query.Bool.Must
			require.Len(t, must, 2)
			assert.Equal(t, termQuery{"channelId": {Value: channelID.String()}}, must[1].Term)
			got := must[0].Text
			require.NotNil(t, got)
			assert.Equal(t, test.wantWord, got.Query)
			assert.Equal(t, []string{"text"}, got.Fields)
			assert.Equal(t, "AND", got.DefaultOperator)
			assert.ElementsMatch(t,
				[]string{"AND", "NOT", "OR", "PREFIX", "PHRASE", "PRECEDENCE", "ESCAPE", "WHITESPACE"},
				strings.Split(got.Flags, "|"),
			)
			assert.Equal(t, ".literal", got.QuoteFieldSuffix)
		})
	}
}
