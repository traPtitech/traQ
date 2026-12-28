package message

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gofrs/uuid"
)

var (
	// ユーザーとグループのnameの和集合
	mentionRegex     = regexp.MustCompile(`:?[@＠]([^\s@＠]{0,31}[^\s@＠:])`)
	userStartsRegex  = regexp.MustCompile(`^[@＠]([a-zA-Z0-9_-]{1,32})`)
	channelPathRegex = regexp.MustCompile(`^[a-zA-Z0-9_/-]+`)
)

const (
	backQuoteRune          = rune('`')
	dollarRune             = rune('$')
	defaultCodeTokenLength = 3
)

// ReplaceMapper メッセージ埋め込み置換マッピング
type ReplaceMapper interface {
	// Channel チャンネルパス(lower-case) -> チャンネルUUID
	Channel(ctx context.Context, path string) (uuid.UUID, bool)
	// ThreadNames 親チャンネル直下のスレッド名 -> スレッドUUID
	ThreadNames(ctx context.Context, parentID uuid.UUID) map[string]uuid.UUID
	// Group グループ名 -> グループUUID
	Group(ctx context.Context, name string) (uuid.UUID, bool)
	// User ユーザーID(lower-case) -> ユーザーUUID
	User(ctx context.Context, name string) (uuid.UUID, bool)
}

// Replacer メッセージ埋め込み置換機
type Replacer struct {
	mapper ReplaceMapper
}

// NewReplacer Replacerを生成します
func NewReplacer(mapper ReplaceMapper) *Replacer {
	return &Replacer{mapper: mapper}
}

// Replace 埋め込みを置換します
func (re *Replacer) Replace(ctx context.Context, m string) string {
	threadNames := make(map[uuid.UUID]map[string]uuid.UUID)
	inCodeBlock := false
	inLatexBlock := false
	codeTokenLength := defaultCodeTokenLength

	lines := strings.Split(m, "\n")
	for i, line := range lines {
		if !inLatexBlock && strings.HasPrefix(line, strings.Repeat("`", codeTokenLength)) {
			// `の数が一致するものと組み合うようにする
			if !inCodeBlock {
				codeTokenLength = countPrefix(line, backQuoteRune)
			} else {
				codeTokenLength = defaultCodeTokenLength
			}

			inCodeBlock = !inCodeBlock
		}
		if !inCodeBlock && strings.HasPrefix(line, "$$") {
			inLatexBlock = !inLatexBlock
		}
		if inCodeBlock || inLatexBlock {
			continue
		}
		// 「```」のブロックでも「$$」ブロック内でもないときに置換

		lines[i] = re.replaceLine(ctx, line, threadNames)
	}
	return strings.Join(lines, "\n")
}

func (re *Replacer) replaceLine(ctx context.Context, line string, threadNames map[uuid.UUID]map[string]uuid.UUID) string {
	var out strings.Builder
	var backtickEnds map[int][]int
	plainStart := 0
	for pos := 0; pos < len(line); {
		rest := line[pos:]
		ch, size := utf8.DecodeRuneInString(rest)
		switch ch {
		case backQuoteRune, dollarRune:
			end := pos + 1
			if ch == backQuoteRune {
				if backtickEnds == nil {
					backtickEnds = backtickRunEnds(line)
				}
				width := countPrefix(rest, backQuoteRune)
				end = pos + width
				ends := backtickEnds[width]
				if next, _ := slices.BinarySearch(ends, end+1); next < len(ends) {
					end = ends[next]
				}
			} else if i := strings.IndexAny(line[end:], "`$"); i >= 0 && line[end+i] == '$' {
				end += i + 1
			}
			// インラインコード/インライン数式の直前までreplaceMention
			out.WriteString(re.replaceMention(ctx, line[plainStart:pos]))
			// インラインコード/インライン数式をスキップ
			out.WriteString(line[pos:end])
			plainStart = end
			pos = end
			continue
		case '#', '＃':
			id, length := re.matchChannel(ctx, rest[size:], threadNames)
			if length > 0 {
				end := pos + size + length
				// #の直前までreplaceMention
				out.WriteString(re.replaceMention(ctx, line[plainStart:pos]))
				raw, _ := json.Marshal(line[pos:end])
				out.WriteString(`!{"type":"channel","raw":`)
				out.Write(raw)
				out.WriteString(`,"id":"`)
				out.WriteString(id.String())
				out.WriteString(`"}`)
				plainStart, pos = end, end
				continue
			}
		}
		pos += size
	}
	// 残った文字列をreplaceMention
	out.WriteString(re.replaceMention(ctx, line[plainStart:]))
	return out.String()
}

func (re *Replacer) replaceMention(ctx context.Context, m string) string {
	return mentionRegex.ReplaceAllStringFunc(m, func(s string) string {
		// 始まりが:なものを除外
		if strings.HasPrefix(s, ":") {
			return s
		}

		name := strings.ToLower(strings.TrimLeft(s, "@＠"))

		if uid, ok := re.mapper.User(ctx, name); ok {
			return fmt.Sprintf(`!{"type":"user","raw":"%s","id":"%s"}`, s, uid)
		}
		if gid, ok := re.mapper.Group(ctx, name); ok {
			return fmt.Sprintf(`!{"type":"group","raw":"%s","id":"%s"}`, s, gid)
		}

		return userStartsRegex.ReplaceAllStringFunc(s, func(s string) string {
			name := strings.ToLower(strings.TrimLeft(s, "@＠"))

			if uid, ok := re.mapper.User(ctx, name); ok {
				return fmt.Sprintf(`!{"type":"user","raw":"%s","id":"%s"}`, s, uid)
			}
			return s
		})
	})
}

func (re *Replacer) matchChannel(ctx context.Context, text string, threadNames map[uuid.UUID]map[string]uuid.UUID) (uuid.UUID, int) {
	bestPossiblePath := channelPathRegex.FindString(text)
	if bestPossiblePath == "" {
		return uuid.Nil, 0
	}
	bestID, found := re.mapper.Channel(ctx, strings.ToLower(bestPossiblePath))
	bestEnd := 0
	if found {
		bestEnd = len(bestPossiblePath)
	}

	// スレッド名の開始位置は、実在する親チャンネルパスの直後。
	var parentID uuid.UUID
	var nameStart int
	for slash, ch := range bestPossiblePath {
		if ch != '/' {
			continue
		}
		parent, ok := re.mapper.Channel(ctx, strings.ToLower(bestPossiblePath[:slash]))
		if !ok {
			break
		}
		parentID, nameStart = parent, slash+1
	}
	if parentID == uuid.Nil || nameStart == len(text) || bestEnd == len(text) {
		return bestID, bestEnd
	}
	candidate := text[nameStart:]
	names, loaded := threadNames[parentID]
	if !loaded {
		names = re.mapper.ThreadNames(ctx, parentID)
		threadNames[parentID] = names
	}
	for name, id := range names {
		length := threadNamePrefixLen(candidate, name)
		if length > 0 && nameStart+length > bestEnd {
			bestID, bestEnd = id, nameStart+length
		}
	}
	return bestID, bestEnd
}

// 小文字化でバイト長が変わる場合も、元の本文で一致したバイト数を返す。
func threadNamePrefixLen(text, name string) int {
	end := 0
	for _, want := range name {
		got, size := utf8.DecodeRuneInString(text[end:])
		if size == 0 || unicode.ToLower(got) != unicode.ToLower(want) {
			return 0
		}
		end += size
	}
	return end
}

// backtickRunEnds は連続するバッククォートの終端位置のマップを返す
func backtickRunEnds(line string) map[int][]int {
	ends := make(map[int][]int)
	for pos := 0; pos < len(line); {
		offset := strings.IndexByte(line[pos:], '`')
		if offset < 0 {
			break
		}
		start := pos + offset
		width := countPrefix(line[start:], backQuoteRune)
		pos = start + width
		ends[width] = append(ends[width], pos)
	}
	return ends
}

func countPrefix(line string, letter rune) int {
	count := 0
	for _, ch := range line {
		if ch != letter {
			break
		}
		count++
	}
	return count
}
