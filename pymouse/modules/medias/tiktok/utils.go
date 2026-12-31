package tiktok

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"pymouse/pymouse/helpers/rapidhttp"
	"pymouse/pymouse/modules/medialib"

	"github.com/lrstanley/go-ytdlp"
)

const (
	downloadDir       = "pymouse/downloads/medias/tiktok"
	userAgent         = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 Chrome/131.0.0.0 Safari/537.36"
	requestRange      = "bytes=0-0"
	tikTokPhotoPath   = "/photo/"
	tikTokVideoPath   = "/video/"
	photoRequestDelay = 2 * time.Second
)

var tikTokPostIDPattern = regexp.MustCompile(`/(?:photo|video)/(\d+)`)
var galleryDLPhotoDownload = sync.Mutex{}

func DownloadPost(ctx context.Context, url string) (*medialib.Download, error) {
	url, err := resolveTikTokURL(ctx, url)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(downloadDir, 0755); err != nil {
		return nil, err
	}
	postID := tikTokPostIDPattern.FindStringSubmatch(url)
	if len(postID) < 2 {
		return nil, fmt.Errorf("could not find TikTok post ID in URL: %s", url)
	}
	postDir := filepath.Join(downloadDir, postID[1])
	if err := os.MkdirAll(postDir, 0755); err != nil {
		return nil, err
	}

	var infos []*ytdlp.ExtractedInfo
	if isPhotoPost(url) {
		metadata, err := downloadPhotos(ctx, postDir, url)
		if err != nil {
			if !hasDownloadedPhotos(postDir) {
				return nil, err
			}
		}
		if len(metadata) > 0 {
			infos = append(infos, &ytdlp.ExtractedInfo{Description: &metadata[0]})
		}
		// Best-effort single extraction for the optional soundtrack on photo posts.
		videoURL := strings.Replace(url, tikTokPhotoPath, tikTokVideoPath, 1)
		videoInfos, videoErr := downloadTikTokAudio(ctx, postDir, videoURL)
		if videoErr == nil && len(videoInfos) > 0 {
			infos = videoInfos
		}
	} else {
		infos, err = downloadTikTokVideo(ctx, postDir, url)
		if err != nil {
			return nil, err
		}
	}

	paths, err := filepath.Glob(filepath.Join(postDir, "*"))
	if err != nil {
		return nil, err
	}
	sort.Strings(paths)
	download := &medialib.Download{Directory: postDir, SourceURL: url, Files: make([]medialib.MediaFile, 0, len(paths))}
	var photos []string
	var audio string
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		kind, ok := medialib.ClassifyMediaKind(path)
		if ok {
			download.Files = append(download.Files, medialib.MediaFile{Path: path, Kind: kind})
			if kind == medialib.MediaPhoto {
				photos = append(photos, path)
			}
		} else if ext := strings.ToLower(filepath.Ext(path)); ext == ".mp3" || ext == ".m4a" {
			audio = path
		}
	}
	if isPhotoPost(url) && len(photos) > 1 {
		slideshow := filepath.Join(postDir, "slideshow.mp4")
		if err := createSlideshow(ctx, photos, audio, slideshow); err != nil {
			return nil, err
		}
		download.Files = append([]medialib.MediaFile{{Path: slideshow, Kind: medialib.MediaVideo}}, download.Files...)
	}
	if len(download.Files) == 0 {
		return nil, fmt.Errorf("yt-dlp returned no TikTok media files")
	}
	if len(infos) > 0 && infos[0] != nil {
		info := infos[0]
		if info.Description != nil {
			download.Description = strings.TrimSpace(*info.Description)
		}
	}
	download.Caption = medialib.MakeCaption(download.Description)
	return download, nil
}

func createSlideshow(ctx context.Context, photos []string, audio, output string) error {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		return fmt.Errorf("ffmpeg is required to create TikTok slideshow videos: %w", err)
	}
	args := []string{"-y", "-hide_banner", "-loglevel", "error"}
	for _, photo := range photos {
		args = append(args, "-loop", "1", "-t", "3", "-i", photo)
	}
	if audio != "" {
		args = append(args, "-i", audio)
	}
	var filters, labels []string
	for i := range photos {
		label := fmt.Sprintf("slide%d", i)
		filters = append(filters, fmt.Sprintf("[%d:v]scale=1080:1920:force_original_aspect_ratio=decrease,pad=1080:1920:(ow-iw)/2:(oh-ih)/2,setsar=1,fps=30[%s]", i, label))
		labels = append(labels, "["+label+"]")
	}
	filters = append(filters, strings.Join(labels, "")+fmt.Sprintf("concat=n=%d:v=1:a=0,format=yuv420p[outv]", len(photos)))
	args = append(args, "-filter_complex", strings.Join(filters, ";"), "-map", "[outv]")
	if audio != "" {
		args = append(args, "-map", fmt.Sprintf("%d:a:0", len(photos)), "-shortest", "-c:a", "aac")
	}
	args = append(args, "-movflags", "+faststart", output)
	if outputLog, err := exec.CommandContext(ctx, ffmpeg, args...).CombinedOutput(); err != nil {
		return fmt.Errorf("failed to create slideshow video: %w: %s", err, strings.TrimSpace(string(outputLog)))
	}
	return nil
}

func downloadTikTokVideo(ctx context.Context, outputDir, url string) ([]*ytdlp.ExtractedInfo, error) {
	output := filepath.Join(outputDir, "video-%(autonumber)03d.%(ext)s")
	run, err := ytdlp.New().
		PrintJSON().
		Output(output).
		Format("best[ext=mp4]/bestvideo+bestaudio/best").
		MergeOutputFormat("mp4").
		Run(ctx, url)
	if err != nil {
		return nil, err
	}
	infos, err := run.GetExtractedInfo()
	if err != nil {
		return nil, err
	}
	return ytdlp.FlattenExtractedInfo(infos), nil
}

func downloadTikTokAudio(ctx context.Context, outputDir, url string) ([]*ytdlp.ExtractedInfo, error) {
	output := filepath.Join(outputDir, "audio.%(ext)s")
	run, err := ytdlp.New().
		PrintJSON().
		Output(output).
		ExtractAudio().
		AudioFormat("mp3").
		AudioQuality("5").
		Run(ctx, url)
	if err != nil {
		return nil, err
	}
	infos, err := run.GetExtractedInfo()
	if err != nil {
		return nil, err
	}
	return ytdlp.FlattenExtractedInfo(infos), nil
}

func hasDownloadedPhotos(dir string) bool {
	paths, err := filepath.Glob(filepath.Join(dir, "*"))
	if err != nil {
		return false
	}
	for _, path := range paths {
		if kind, ok := medialib.ClassifyMediaKind(path); ok && kind == medialib.MediaPhoto {
			if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() && info.Size() > 0 {
				return true
			}
		}
	}
	return false
}

func resolveTikTokURL(ctx context.Context, rawURL string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "", fmt.Errorf("invalid TikTok URL: %q", rawURL)
	}

	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	response, err := rapidhttp.Request(rapidhttp.GetHTTPClient(), rapidhttp.HTTPStruct{
		Method:  "GET",
		URL:     parsed.String(),
		Context: ctx,
		Headers: map[string]string{
			"User-Agent": userAgent,
			"Range":      requestRange,
		},
	})
	if err != nil {
		return "", fmt.Errorf("failed to resolve TikTok short URL: %w", err)
	}
	defer response.Body.Close()

	if response.Request != nil && response.Request.URL != nil &&
		strings.Contains(strings.ToLower(response.Request.URL.Host), "tiktok.com") {
		return response.Request.URL.String(), nil
	}
	return parsed.String(), nil
}

func isPhotoPost(url string) bool {
	return strings.Contains(strings.ToLower(url), tikTokPhotoPath)
}

func downloadPhotos(ctx context.Context, outputDir, url string) ([]string, error) {
	binary, err := exec.LookPath("gallery-dl")
	if err != nil {
		return nil, fmt.Errorf("gallery-dl is required for TikTok photo posts; install it with pipx install gallery-dl: %w", err)
	}
	// gallery-dl fans out image requests by default. Serialize TikTok photo
	// downloads in this process and force a single worker to avoid CDN thread limits.
	galleryDLPhotoDownload.Lock()
	defer galleryDLPhotoDownload.Unlock()
	cmd := exec.CommandContext(ctx, binary,
		"--config-ignore",
		"--no-input",
		"--retries", "2",
		"--sleep-request", fmt.Sprintf("%.0f", photoRequestDelay.Seconds()),
		"--sleep-429", "30",
		"--sleep-retries", "exp=2",
		"--directory", outputDir,
		"--filename", "{num:>03}.{extension}",
		"--Print", "post:{desc}",
		url,
	)
	output, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, fmt.Errorf("gallery-dl failed: %w: %s", err, strings.TrimSpace(string(output)))
	}
	var metadata []string
	for _, line := range strings.Split(string(output), "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(line, "post:"))
		if line != "" && !strings.HasPrefix(line, "[tiktok]") {
			metadata = append(metadata, line)
		}
	}
	return metadata, nil
}
