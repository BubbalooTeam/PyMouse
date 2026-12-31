package youtube

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"pymouse/pymouse/config"
	"pymouse/pymouse/helpers/rapidhttp"
	"pymouse/pymouse/helpers/utils"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/lrstanley/go-ytdlp"
	"github.com/mymmrac/telego"
	"github.com/patrickmn/go-cache"
	"github.com/raitonoberu/ytsearch"
	"github.com/sirupsen/logrus"
)

type VidCacheInformations struct {
	UUID            string
	VidInformations []*ytsearch.VideoItem
}

type VidExtractCacheInformations struct {
	UUID           string
	VideoChannel   string
	VideoDuration  int64
	VideoID        string
	VideoTitle     string
	VideoThumbnail string
	Formats        map[string]map[string]int64
}

var (
	vidCache         = cache.New(15*time.Minute, 30*time.Minute)
	vidCallbackCache = cache.New(15*time.Minute, 30*time.Minute)
	YouTubeRegex_URL = regexp.MustCompile(`(?m)http(?:s?):\/\/(?:www\.)?(?:music\.)?youtu(?:be\.com\/(watch\?v=|shorts\/|embed\/)|\.be\/|)(?P<id>[\w\-\_]{11})(?:&(amp;)?[\w\?=]*)?`)
)

func SetYouTubeSearchCache(uuid string, videos []*ytsearch.VideoItem) {
	vidCache.Set(uuid, VidCacheInformations{
		UUID:            uuid,
		VidInformations: videos,
	}, cache.DefaultExpiration)
}

func GetYouTubeSearchCache(uuid string) (*VidCacheInformations, bool) {
	if v, found := vidCache.Get(uuid); found {
		val, ok := v.(VidCacheInformations)
		if !ok {
			return nil, false
		}
		if uuid == val.UUID {
			return &val, true
		}
	}
	return nil, false
}

func SetYouTubeVideoCallbackCache(
	uuid string,
	videoChannel string,
	videoDuration int64,
	videoID string,
	videoTitle string,
	videoThumbnail string,
	formats map[string]map[string]int64,
) {
	vidCallbackCache.Set(uuid, VidExtractCacheInformations{
		UUID:           uuid,
		VideoChannel:   videoChannel,
		VideoDuration:  videoDuration,
		VideoID:        videoID,
		VideoTitle:     videoTitle,
		VideoThumbnail: videoThumbnail,
		Formats:        formats,
	}, cache.DefaultExpiration)
}

func GetYouTubeVideoCallbackCache(uuid string) (*VidExtractCacheInformations, bool) {
	if v, found := vidCallbackCache.Get(uuid); found {
		val, ok := v.(VidExtractCacheInformations)
		if !ok {
			return nil, false
		}
		if uuid == val.UUID {
			return &val, true
		}
	}
	return nil, false
}

func GetThumbURL(VideoID string) (ThumbURL string) {
	client := rapidhttp.GetHTTPClient()
	ThumbQuality := []string{
		"maxresdefault.jpg", // Best quality
		"hqdefault.jpg",
		"sddefault.jpg",
		"mqdefault.jpg",
		"default.jpg", // Worst quality
	}
	ThumbURL = "https://imgur.com/4LwPLai"
	for _, Quality := range ThumbQuality {
		ThumbLink := fmt.Sprintf("https://i.ytimg.com/vi/%s/%s", VideoID, Quality)

		// Getting Thumbnail Informations
		response, err := rapidhttp.Request(
			client,
			rapidhttp.HTTPStruct{
				Method: "GET",
				URL:    ThumbLink,
			},
		)
		if err != nil {
			logrus.Errorf("An error occurred.\n\n- VideoID: %s\nQuality: %s\nError: %v", VideoID, Quality, err)
			continue
		}
		if response.StatusCode == 200 {
			ThumbURL = ThumbLink
			break
		}
	}
	return ThumbURL
}

// openYouTubeThumbnail downloads a small JPEG that Telegram can attach to an
// uploaded audio or video. Telegram ignores thumbnail URLs and only accepts a
// newly uploaded file for this field.
func openYouTubeThumbnail(videoID string) (*os.File, error) {
	url := fmt.Sprintf("https://i.ytimg.com/vi/%s/default.jpg", videoID)
	response, err := rapidhttp.Request(rapidhttp.GetHTTPClient(), rapidhttp.HTTPStruct{
		Method: "GET",
		URL:    url,
	})
	if err != nil {
		return nil, fmt.Errorf("download YouTube thumbnail: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return nil, fmt.Errorf("download YouTube thumbnail: HTTP %d", response.StatusCode)
	}

	file, err := os.CreateTemp("", "pymouse-ytdl-thumbnail-*.jpg")
	if err != nil {
		return nil, fmt.Errorf("create YouTube thumbnail file: %w", err)
	}
	if _, err := io.Copy(file, io.LimitReader(response.Body, 200*1024+1)); err != nil {
		file.Close()
		os.Remove(file.Name())
		return nil, fmt.Errorf("save YouTube thumbnail: %w", err)
	}
	if info, err := file.Stat(); err != nil || info.Size() > 200*1024 {
		file.Close()
		os.Remove(file.Name())
		if err != nil {
			return nil, fmt.Errorf("inspect YouTube thumbnail: %w", err)
		}
		return nil, fmt.Errorf("YouTube thumbnail exceeds Telegram's 200 KB limit")
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		file.Close()
		os.Remove(file.Name())
		return nil, fmt.Errorf("rewind YouTube thumbnail: %w", err)
	}
	return file, nil
}

func GetVideoInformations(
	videoInformations []*ytsearch.VideoItem,
	page int,
) *ytsearch.VideoItem {
	pageIndex := page - 1
	if pageIndex < 0 || videoInformations == nil || pageIndex >= len(videoInformations) {
		logrus.Errorf("failed to extract information from YouTube scrolling video.")
		return nil
	}

	return videoInformations[pageIndex]

}

func GetYouTubeScrollText(
	video *ytsearch.VideoItem,
	l func(string) string,
) string {
	videoText := fmt.Sprintf("<a href=\"%s\">%s</a>", video.URL, video.Title)
	videoText += fmt.Sprintf(l("youtube-dl.formatter.published-time"), video.PublishedTime)
	videoText += fmt.Sprintf(l("youtube-dl.formatter.duration-time"), utils.TimeFormatter(float64(video.Duration)))
	videoText += fmt.Sprintf(l("youtube-dl.formatter.views-count"), utils.FormatInteger(video.ViewCount))
	videoText += fmt.Sprintf(l("youtube-dl.formatter.creator-of-content"), video.Channel.Title)
	return videoText
}

func getSize(f *ytdlp.ExtractedFormat, duration *float64) int64 {
	if f.FileSize != nil {
		return int64(*f.FileSize)
	}

	if f.FileSizeApprox != nil {
		return int64(*f.FileSizeApprox)
	}

	if f.TBR != nil && duration != nil {
		bits := (*f.TBR * *duration * 1000) / 8
		return int64(bits)
	}

	return 0
}

func MP3getSize(duration float64) int64 {
	audioBitrate := 245.9
	bits := (audioBitrate * duration * 1000) / 8
	return int64(bits)
}

func ExtractVideoInfo(videoID string) (*ytdlp.ExtractedInfo, error) {
	url := fmt.Sprintf("https://www.youtube.com/watch?v=%s", videoID)

	newCommand := func() *ytdlp.Command {
		dl := ytdlp.New().
			FormatSort("res,ext:mp4").
			SkipDownload().
			PrintJSON().
			JsRuntimes(denoRuntime()).
			RemoteComponents("ejs:npm")

		if cookiePath, err := filepath.Abs("youtubeCookies.txt"); err == nil {
			if _, err := os.Stat(cookiePath); err == nil {
				dl = dl.Cookies(cookiePath)
			}
		}

		return dl
	}

	for attempt := 0; attempt < 2; attempt++ {
		dl := newCommand()
		if attempt == 1 {
			dl = dl.ExtractorArgs("youtube:player_client=web_safari,web,android")
		}

		run, err := dl.Run(context.TODO(), url)
		if err == nil {
			video, extractErr := run.GetExtractedInfo()
			if extractErr == nil && len(video) > 0 {
				return video[0], nil
			}
			if extractErr != nil {
				err = extractErr
			}
		}

		logrus.WithFields(logrus.Fields{
			"attempt":  attempt + 1,
			"video_id": videoID,
		}).WithError(err).Warn("failed to extract YouTube video information")
	}

	return nil, fmt.Errorf("failed to process video informations: yt-dlp could not obtain playable formats")

}

func absInt(a, b int) int {
	if a > b {
		return a - b
	}
	return b - a
}

// closestQual retorna a qualidade de qualList mais próxima do height h.
// Em caso de empate, escolhe a menor (não promete qualidade acima do disponível).
func closestQual(h int, qualList []string) string {
	var bestQual string
	var bestDiff int
	var bestVal int
	found := false

	for _, q := range qualList {
		var val int
		fmt.Sscanf(q, "%dp", &val)
		diff := absInt(val, h)
		if !found || diff < bestDiff || (diff == bestDiff && val < bestVal) {
			bestQual = q
			bestDiff = diff
			bestVal = val
			found = true
		}
	}

	return bestQual
}

func GetQualMap(videoInfo *ytdlp.ExtractedInfo, qualList []string) (map[string]map[string]int64, bool) {
	qualDict := map[string]map[string]int64{}

	for _, f := range videoInfo.Formats {
		formatID := ""
		if f.FormatID != nil {
			formatID = *f.FormatID
		}

		size := getSize(f, videoInfo.Duration)

		if f.Height == nil {
			continue
		}

		// Ignora storyboards e outros formatos sem codec de vídeo real
		// (ex.: ext mhtml, vcodec none), que não baixam como vídeo.
		if f.VCodec == nil || *f.VCodec == "none" {
			continue
		}

		res := closestQual(int(*f.Height), qualList)

		if qualDict[res] == nil {
			qualDict[res] = map[string]int64{}
		}

		qualDict[res][formatID] = size
	}

	if len(qualDict) == 0 {
		return nil, false
	}

	return qualDict, true
}

func GetDownloadButton(callbackKey string, videoInfo *ytdlp.ExtractedInfo, userID int64) (*telego.InlineKeyboardMarkup, error) {
	qualList := []string{"2160p", "1440p", "1080p", "720p", "480p", "360p", "240p", "144p"}
	callbackQualDict := map[string]map[string]int64{}
	videoID := ""
	if videoInfo.ID != "" {
		videoID = videoInfo.ID
	}

	qualDict, found := GetQualMap(videoInfo, qualList)
	if !found {
		return nil, fmt.Errorf("failed to extract quality list.")
	}

	var rows [][]telego.InlineKeyboardButton
	var currentRow []telego.InlineKeyboardButton

	for _, q := range qualList {
		frmtDict := qualDict[q]

		if len(frmtDict) == 0 {
			continue
		}

		var bestID string
		var bestSize int64
		var bestInt int

		for id, s := range frmtDict {
			idInt, _ := strconv.Atoi(id)

			if idInt > bestInt {
				bestInt = idInt
				bestID = id
				bestSize = s
			}
		}

		if bestID == "" && bestSize == 0 {
			continue
		}
		if callbackQualDict[bestID] == nil {
			callbackQualDict[bestID] = map[string]int64{}
		}

		callbackQualDict[bestID][bestID] = bestSize
		currentRow = append(currentRow, telego.InlineKeyboardButton{
			Text: fmt.Sprintf("📹 %s (%s)", q, utils.HumanBytes(bestSize)),
			CallbackData: fmt.Sprintf(
				"yt|dl|%s|%s|%d|v",
				callbackKey,
				bestID,
				userID,
			),
		})

		if len(currentRow) == 2 {
			rows = append(rows, currentRow)
			currentRow = []telego.InlineKeyboardButton{}
		}
	}

	if len(currentRow) > 0 {
		rows = append(rows, currentRow)
	}
	SetYouTubeVideoCallbackCache(
		callbackKey,
		*videoInfo.Channel,
		int64(*videoInfo.Duration),
		videoID,
		*videoInfo.Title,
		GetThumbURL(videoInfo.ID),
		callbackQualDict,
	)

	markup := telego.InlineKeyboardMarkup{
		InlineKeyboard: rows,
	}

	return &markup, nil
}

func DownloadByFormatID(videoID string, formatID int) (string, error) {
	dir := fmt.Sprintf("%s/medias/youtubedl", config.DownloadPath)

	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", err
	}

	url := fmt.Sprintf("https://www.youtube.com/watch?v=%s", videoID)

	var dl *ytdlp.Command
	var template string
	var ext string
	var suffix string

	if formatID == 140 {
		template = fmt.Sprintf("%s/%%(title)s_a.%%(ext)s", dir)
		ext = "mp3"
		suffix = "_a"

		dl = ytdlp.New().
			ExtractAudio().
			AudioFormat("mp3").
			AudioQuality("0").
			EmbedMetadata().
			Output(template)
	} else {
		template = fmt.Sprintf("%s/%%(title)s_v.%%(ext)s", dir)
		ext = "mp4"
		suffix = "_v"

		dl = ytdlp.New().
			Format(fmt.Sprintf("%d+bestaudio", formatID)).
			MergeOutputFormat("mp4").
			Output(template)
	}

	dl.JsRuntimes(denoRuntime()).
		RemoteComponents("ejs:npm")
	dl.PrintJSON()

	if cookiePath, err := filepath.Abs("youtubeCookies.txt"); err == nil {
		if _, err := os.Stat(cookiePath); err == nil {
			dl.Cookies(cookiePath)
		}
	}

	run, err := dl.Run(context.TODO(), url)
	if err != nil {
		return "", err
	}

	video, err := run.GetExtractedInfo()
	if err != nil {
		return "", fmt.Errorf("failed to extract informations!")
	}

	videoInfo := video[0]

	var base string
	if videoInfo.AltFilename != nil {
		base = filepath.Base(*videoInfo.AltFilename)
		base = strings.TrimSuffix(base, filepath.Ext(base))
	}

	files, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}

	var filename string

	for _, f := range files {
		name := f.Name()

		if strings.HasPrefix(name, base) &&
			strings.Contains(name, suffix) &&
			strings.HasSuffix(name, "."+ext) {

			filename = filepath.Join(dir, name)
			break
		}
	}

	if filename == "" {
		return "", fmt.Errorf("final file not found")
	}

	dirname := filepath.Dir(filename)
	file := filepath.Base(filename)

	fileExt := filepath.Ext(file)
	name := strings.TrimSuffix(file, fileExt)

	sanitized := utils.SanitizeFilename(name)

	if sanitized != name {
		newPath := filepath.Join(dirname, sanitized+fileExt)

		if _, err := os.Stat(newPath); err == nil {
			for i := 1; i <= 10; i++ {
				try := filepath.Join(dirname, fmt.Sprintf("%s_%d%s", sanitized, i, fileExt))
				if _, err := os.Stat(try); os.IsNotExist(err) {
					newPath = try
					break
				}
			}
		}

		if err := os.Rename(filename, newPath); err != nil {
			return "", err
		}

		filename = newPath
	}

	return filename, nil
}

func denoRuntime() string {
	if path, err := exec.LookPath("deno"); err == nil {
		return "deno:" + path
	}
	for _, path := range []string{"/root/.local/bin/deno", "/root/.deno/bin/deno", "/home/davi/.local/bin/deno", "/usr/local/bin/deno"} {
		if _, err := os.Stat(path); err == nil {
			return "deno:" + path
		}
	}
	return "deno"
}
