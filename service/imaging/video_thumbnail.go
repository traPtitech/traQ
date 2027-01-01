package imaging

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	ffmpeg "github.com/u2takey/ffmpeg-go"
)

// Restrict inputs to standalone video files, excluding playlists and manifests.
const videoFormats = "mov,mp4,m4a,3gp,3g2,mj2,matroska,webm,avi,flv,mpeg,mpegts,mpegvideo,ogg,asf,mjpeg,h264,hevc,ivf,mxf,rm,dv,live_flv,av1,obu"

const videoThumbnailTimeout = 30 * time.Second

var errVideoThumbnailTimeout = errors.New("video thumbnail generation timed out")

// IsVideoMIME reports whether a MIME type has a nonempty video subtype.
func IsVideoMIME(mimeType string) bool {
	const prefix = "video/"
	return len(mimeType) > len(prefix) && strings.EqualFold(mimeType[:len(prefix)], prefix)
}

// generateVideoThumbnail decodes the second video frame and returns it as an
// image. FFmpeg's select filter counts decoded frames from zero, so n=1 is the
// second frame.
func generateVideoThumbnail(ctx context.Context, src io.Reader, maxPixels int, maxSize image.Point) (image.Image, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if maxPixels <= 0 || maxSize.X <= 0 || maxSize.Y <= 0 {
		return nil, fmt.Errorf("invalid video thumbnail limits")
	}
	input, err := os.CreateTemp("", "traq-video-thumbnail-*")
	if err != nil {
		return nil, fmt.Errorf("failed to create temporary video file: %w", err)
	}
	inputPath := input.Name()
	defer os.Remove(inputPath)

	if _, err := io.Copy(input, &videoContextReader{ctx: ctx, src: src}); err != nil {
		_ = input.Close()
		return nil, fmt.Errorf("failed to copy video to temporary file: %w", err)
	}
	if err := input.Close(); err != nil {
		return nil, fmt.Errorf("failed to close temporary video file: %w", err)
	}
	cmdCtx, cancel := context.WithTimeout(ctx, videoThumbnailTimeout)
	defer cancel()

	// Inspect the encoded dimensions before starting thumbnail decoding.
	probeCmd := exec.CommandContext(cmdCtx, "ffprobe", "-v", "error", "-format_whitelist", videoFormats, "-protocol_whitelist", "file",
		"-max_pixels", strconv.Itoa(maxPixels), "-select_streams", "v:0",
		"-show_entries", "stream=width,height", "-of", "json", inputPath)
	var probeErrors bytes.Buffer
	probeCmd.Stderr = &probeErrors
	probe, err := probeCmd.Output()
	// ffprobe can report zero dimensions and exit successfully after rejecting an oversized frame.
	if strings.Contains(probeErrors.String(), "exceeds specified max pixel count") {
		return nil, ErrPixelLimitExceeded
	}
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(cmdCtx.Err(), context.DeadlineExceeded) {
			return nil, errVideoThumbnailTimeout
		}
		return nil, fmt.Errorf("failed to probe video dimensions: %w", err)
	}
	var metadata struct {
		Streams []struct{ Width, Height int }
	}
	if err := json.Unmarshal(probe, &metadata); err != nil {
		return nil, fmt.Errorf("failed to parse video dimensions: %w", err)
	}
	if len(metadata.Streams) == 0 || metadata.Streams[0].Width <= 0 || metadata.Streams[0].Height <= 0 {
		return nil, fmt.Errorf("missing video dimensions")
	}
	if metadata.Streams[0].Width > maxPixels/metadata.Streams[0].Height {
		return nil, ErrPixelLimitExceeded
	}

	var output bytes.Buffer
	var stderr bytes.Buffer
	stream := ffmpeg.Input(inputPath, ffmpeg.KwArgs{
		"format_whitelist":   videoFormats,
		"protocol_whitelist": "file",
		"max_pixels":         maxPixels,
	}).Get("v:0").
		Filter("select", ffmpeg.Args{"eq(n,1)"}).
		Filter("scale", ffmpeg.Args{
			fmt.Sprintf("max(1,trunc(min(iw*sar,min(%d,%d*dar))))", maxSize.X, maxSize.Y),
			// When the ideal width is below one pixel, use the closest representable width and cap the height.
			fmt.Sprintf("max(1,min(%d,trunc(ow/dar)))", maxSize.Y),
		}).
		Filter("setsar", ffmpeg.Args{"1"}).
		Output("pipe:1", ffmpeg.KwArgs{
			"format":  "image2pipe",
			"vcodec":  "png",
			"vframes": 1,
		})
	// Set the command context before WithOutput adds its context values.
	stream.Context = cmdCtx
	err = stream.WithOutput(&output).WithErrorOutput(&stderr).Run()
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(cmdCtx.Err(), context.DeadlineExceeded) {
			return nil, errVideoThumbnailTimeout
		}
		return nil, fmt.Errorf("failed to decode second video frame: %w: %s", err, strings.TrimSpace(stderr.String()))
	}

	thumbnail, err := png.Decode(&output)
	if err != nil {
		return nil, fmt.Errorf("failed to decode generated thumbnail: %w", err)
	}
	return thumbnail, nil
}

// Check cancellation between reads; an arbitrary blocking Reader itself cannot
// be interrupted here. HTTP request bodies are closed by their request owner.
type videoContextReader struct {
	ctx context.Context
	src io.Reader
}

func (r *videoContextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.src.Read(p)
}
