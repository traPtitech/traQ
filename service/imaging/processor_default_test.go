package imaging

import (
	"bytes"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"io"
	"os"
	"testing"

	"github.com/samber/lo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/traPtitech/traQ/testutils"
)

const testdataFolder = "../../testdata/images/"

func mustOpen(path string) *os.File {
	fp, err := os.Open(testdataFolder + path)
	if err != nil {
		panic(err)
	}
	return fp
}

func setup() (Processor, *os.File) {
	processor := NewProcessor(Config{
		MaxPixels:        500 * 500,
		Concurrency:      1,
		ThumbnailMaxSize: image.Point{50, 50},
	})
	return processor, mustOpen("test.png")
}

func assertImg(t *testing.T, actualImg image.Image, expectedFilePath string) {
	t.Helper()

	// PNG's compressed representation can change between Go releases, so
	// compare the decoded image rather than encoder-specific bytes.
	fpExpected := mustOpen(expectedFilePath)
	defer fpExpected.Close()
	expectedImg, err := png.Decode(fpExpected)
	require.NoError(t, err)
	require.Equal(t, expectedImg.Bounds(), actualImg.Bounds())

	bounds := expectedImg.Bounds()
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			er, eg, eb, ea := expectedImg.At(x, y).RGBA()
			ar, ag, ab, aa := actualImg.At(x, y).RGBA()
			if !assert.Equal(t,
				[4]uint32{er, eg, eb, ea},
				[4]uint32{ar, ag, ab, aa},
				"pixel at (%d, %d)", x, y,
			) {
				return
			}
		}
	}
}

func TestProcessorDefault_Thumbnail(t *testing.T) {
	t.Parallel()

	processor, fpActual := setup()
	defer fpActual.Close()
	actualImg, err := processor.ImageThumbnail(t.Context(), fpActual)
	assert.Nil(t, err)
	assertImg(t, actualImg, "test_thumbnail.png")
}

func TestProcessorDefault_Fit(t *testing.T) {
	t.Parallel()

	processor, fp := setup()
	defer fp.Close()
	actualImg, err := processor.Fit(t.Context(), fp, 100, 100)
	assert.Nil(t, err)
	assertImg(t, actualImg, "test_fit.png")
}

func TestProcessorDefault_FitAnimationGIF(t *testing.T) {
	t.Parallel()

	test := []struct {
		name   string
		file   string
		reader io.Reader
		want   []byte
		err    error
	}{
		{
			name:   "invalid (empty)",
			reader: bytes.NewBufferString(""),
			want:   nil,
			err:    ErrInvalidImageSrc,
		},
		{
			name:   "invalid (invalid gif)",
			reader: io.LimitReader(testutils.MustOpenGif("tooth.gif"), 10),
			want:   nil,
			err:    ErrInvalidImageSrc,
		},
		{
			name: "success (mushroom 正方形、小サイズ)",
			file: "mushroom.gif",
			want: lo.Must(io.ReadAll(testutils.MustOpenGif("mushroom_resized.gif"))),
			err:  nil,
		},
		{
			name: "success (tooth 正方形、DisposalBackground)",
			file: "tooth.gif",
			want: lo.Must(io.ReadAll(testutils.MustOpenGif("tooth_resized.gif"))),
			err:  nil,
		},
		{
			name: "success (new_year 横長)",
			file: "new_year.gif",
			want: lo.Must(io.ReadAll(testutils.MustOpenGif("new_year_resized.gif"))),
			err:  nil,
		},
		{
			name: "success (miku 縦長、差分最適化)",
			file: "miku.gif",
			want: lo.Must(io.ReadAll(testutils.MustOpenGif("miku_resized.gif"))),
			err:  nil,
		},
		{
			name: "success (frog 縦長、DisposalBackground + 背景色不整合)",
			file: "frog.gif",
			want: lo.Must(io.ReadAll(testutils.MustOpenGif("frog_resized.gif"))),
			err:  nil,
		},
		{
			name: "success (surprised 正方形、グローバルカラーテーブルなし)",
			file: "surprised.gif",
			want: lo.Must(io.ReadAll(testutils.MustOpenGif("surprised_resized.gif"))),
			err:  nil,
		},
	}

	test = append(test, []struct {
		name   string
		file   string
		reader io.Reader
		want   []byte
		err    error
	}{
		{
			name:   "too large (論理画面が巨大)",
			reader: bytes.NewReader(mustEncodeGIF(t, 65535, 65535, 1, 0)),
			err:    ErrPixelLimitExceeded,
		},
		{
			name:   "too large (フレーム数が多すぎる)",
			reader: bytes.NewReader(mustEncodeGIF(t, 500, 500, 500*500*maxGIFTotalPixelsMultiplier/(500*500)+1, 0)),
			err:    ErrPixelLimitExceeded,
		},
		{
			name:   "too large (画素数は小さいがフレーム数が上限を超える)",
			reader: bytes.NewReader(mustEncodeGIF(t, 1, 1, maxGIFFrames+1, 0)),
			err:    ErrPixelLimitExceeded,
		},
		{
			name:   "invalid (論理画面の高さが0)",
			reader: bytes.NewReader(mustEncodeGIF(t, 500, 0, 1, 0)),
			err:    ErrInvalidImageSrc,
		},
	}...)

	for _, tt := range test {
		tt := tt

		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			processor, _ := setup()
			if tt.file != "" { // ファイルはこのタイミングで開かないと正常なデータにならない
				tt.reader = testutils.MustOpenGif(tt.file)
			}

			actual, err := processor.FitAnimationGIF(tt.reader, 256, 256)
			if tt.err != nil {
				assert.Equal(t, tt.err, err)
			} else {
				assert.Nil(t, err)
				assert.Equal(t, tt.want, lo.Must(io.ReadAll(actual)))
			}
		})
	}
}

func TestProcessorDefault_FitAnimationGIF_BackgroundIndexOutOfRange(t *testing.T) {
	t.Parallel()

	processor, _ := setup()
	// グローバルカラーテーブル(2色)の範囲外を指す背景色インデックス
	src := mustEncodeGIF(t, 500, 500, 2, 200)
	actual, err := processor.FitAnimationGIF(bytes.NewReader(src), 256, 256)
	require.NoError(t, err)
	g, err := gif.DecodeAll(actual)
	require.NoError(t, err)
	assert.Equal(t, 256, g.Config.Width)
	assert.Equal(t, 256, g.Config.Height)
	assert.Len(t, g.Image, 2)
}

// mustEncodeGIF 論理画面サイズが width x height で、1x1のフレームを frames 枚持つGIFを生成します
func mustEncodeGIF(t *testing.T, width, height, frames int, backgroundIndex byte) []byte {
	t.Helper()

	palette := color.Palette{color.Black, color.White}
	g := &gif.GIF{
		Config: image.Config{
			ColorModel: palette,
			Width:      width,
			Height:     height,
		},
		BackgroundIndex: backgroundIndex,
	}
	for range frames {
		g.Image = append(g.Image, image.NewPaletted(image.Rect(0, 0, 1, min(1, height)), palette))
		g.Delay = append(g.Delay, 0)
		g.Disposal = append(g.Disposal, gif.DisposalBackground)
	}

	buf := new(bytes.Buffer)
	require.NoError(t, gif.EncodeAll(buf, g))
	return buf.Bytes()
}
