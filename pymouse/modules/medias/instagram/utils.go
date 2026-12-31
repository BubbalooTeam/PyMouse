package instagram

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"pymouse/pymouse/helpers/rapidhttp"
	"pymouse/pymouse/modules/medialib"

	"github.com/PuerkitoBio/goquery"
	"github.com/lrstanley/go-ytdlp"
	"github.com/sirupsen/logrus"
)

const downloadDir = "pymouse/downloads/medias/instagram"

var instagramPostIDPattern = regexp.MustCompile(`/(?:p|reel|reels|tv)/([\w-]+)`)

var jsStringPattern = regexp.MustCompile(`"(?:\\.|[^"\\])*"`)

var errRestricted = errors.New("instagram restricted this post for logged-out access")

const (
	instagramDocID      = "8845758582119845"
	instagramAppID      = "936619743392459"
	instagramBrowserUA  = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Safari/537.36"
	instagramReferer    = "https://www.instagram.com/"
	instagramYTDLPAgent = "Mozilla/5.0 (iPhone; CPU iPhone OS 16_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/16.0 Mobile/15E148 Safari/604.1"
)

type instagramMediaNode struct {
	URL     string
	IsVideo bool
}

func newSession() *http.Client {
	client := *rapidhttp.GetHTTPClient()
	if jar, err := cookiejar.New(nil); err == nil {
		client.Jar = jar
	}
	return &client
}

func instagramDo(client *http.Client, request *http.Request) ([]byte, string, error) {
	response, err := client.Do(request)
	if err != nil {
		return nil, "", err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 4<<20))
	if err != nil {
		return nil, "", err
	}
	if response.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("instagram: status %d: %.200s", response.StatusCode, body)
	}
	return body, response.Request.URL.String(), nil
}

func instagramGet(ctx context.Context, client *http.Client, target string) ([]byte, string, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, "", err
	}
	for k, v := range map[string]string{
		"User-Agent":                instagramBrowserUA,
		"Accept":                    "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8",
		"Accept-Language":           "en-US,en;q=0.9",
		"Sec-Fetch-Dest":            "document",
		"Sec-Fetch-Mode":            "navigate",
		"Sec-Fetch-Site":            "none",
		"Upgrade-Insecure-Requests": "1",
	} {
		request.Header.Set(k, v)
	}
	return instagramDo(client, request)
}

func DownloadPost(ctx context.Context, postURL string) (*medialib.Download, error) {
	client := newSession()

	if strings.Contains(postURL, "/share/") {
		_, finalURL, err := instagramGet(ctx, client, postURL)
		if err != nil {
			return nil, fmt.Errorf("instagram: failed to resolve link: %w", err)
		}
		postURL = finalURL
	}

	matches := instagramPostIDPattern.FindStringSubmatch(postURL)
	if len(matches) < 2 {
		return nil, fmt.Errorf("could not find Instagram post code in URL: %s", postURL)
	}
	postCode := matches[1]
	postDir := filepath.Join(downloadDir, postCode)
	if err := os.MkdirAll(postDir, 0755); err != nil {
		return nil, err
	}

	log := logrus.WithField("post", postCode)
	isReel := strings.Contains(postURL, "/reel/") || strings.Contains(postURL, "/reels/") || strings.Contains(postURL, "/tv/")

	var (
		paths       []string
		description string
		directErr   error
	)

	nodes, desc, err := fetchFromPages(ctx, client, postCode)
	if err != nil {
		log.Warnf("instagram: pages failed, trying GraphQL: %v", err)
		nodes, desc, err = fetchFromGraphQL(ctx, client, postCode)
	}
	if err == nil && isReel && !hasVideo(nodes) {
		err = errors.New("instagram: reel data has no video")
	}
	if err != nil {
		directErr = err
		log.Warnf("instagram: GraphQL failed: %v", err)
	} else {
		description = desc
		for i, node := range nodes {
			path, err := downloadInstagramMediaFile(ctx, postDir, i+1, node)
			if err != nil {
				log.Warnf("instagram: failed to download media %d: %v", i+1, err)
				continue
			}
			paths = append(paths, path)
		}
	}

	if len(paths) == 0 {
		run, err := ytdlp.New().
			PrintJSON().
			NoPlaylist().
			Output(filepath.Join(postDir, "media-%(autonumber)03d.%(ext)s")).
			UserAgent(instagramYTDLPAgent).
			Run(ctx, postURL)
		if err != nil {
			return nil, fmt.Errorf("instagram download failed (direct: %v): %w", directErr, err)
		}
		if infos, err := run.GetExtractedInfo(); err == nil && len(infos) > 0 &&
			infos[0] != nil && infos[0].Description != nil && description == "" {
			description = strings.TrimSpace(*infos[0].Description)
		}
		all, err := filepath.Glob(filepath.Join(postDir, "*"))
		if err != nil {
			return nil, err
		}
		for _, path := range all {
			if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
				paths = append(paths, path)
			}
		}
	}

	medialib.SortPaths(paths)

	download := &medialib.Download{
		Directory:   postDir,
		SourceURL:   postURL,
		Description: description,
		Files:       make([]medialib.MediaFile, 0, len(paths)),
	}
	for _, path := range paths {
		if kind, ok := medialib.ClassifyMediaKind(path); ok {
			download.Files = append(download.Files, medialib.MediaFile{Path: path, Kind: kind})
		}
	}
	if len(download.Files) == 0 {
		return nil, fmt.Errorf("instagram download failed: no supported Instagram media files")
	}
	download.Caption = medialib.MakeCaption(description)
	return download, nil
}

func fetchFromPages(ctx context.Context, client *http.Client, code string) ([]instagramMediaNode, string, error) {
	targets := []string{
		"https://www.instagram.com/p/" + code + "/embed/captioned/",
		"https://www.instagram.com/p/" + code + "/",
	}
	var failures []error
	for i, target := range targets {
		body, finalURL, err := instagramGet(ctx, client, target)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		nodes, desc, err := parseEmbed(string(body), code)
		if err == nil {
			if desc == "" {
				desc = htmlCaption(string(body))
			}
			if desc == "" {
				logrus.Warnf("instagram: no caption found for %s on page %d", code, i+1)
			}
			return nodes, desc, nil
		}
		dump := filepath.Join(downloadDir, fmt.Sprintf("%s-page%d.html", code, i+1))
		if writeErr := os.WriteFile(dump, body, 0600); writeErr != nil {
			dump = "not saved"
		}
		failures = append(failures, fmt.Errorf("%w (%d bytes, final url %s, dump %s)", err, len(body), finalURL, dump))
	}
	return nil, "", errors.Join(failures...)
}

func hasVideo(nodes []instagramMediaNode) bool {
	for _, node := range nodes {
		if node.IsVideo {
			return true
		}
	}
	return false
}

func htmlCaption(page string) string {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(page))
	if err != nil {
		return ""
	}
	caption := doc.Find(".Caption").First().Clone()
	caption.Find(".CaptionUsername, .CaptionComments").Remove()
	return strings.TrimSpace(caption.Text())
}

func parseEmbed(page, code string) ([]instagramMediaNode, string, error) {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(page))
	if err != nil {
		return nil, "", err
	}

	var roots []any
	doc.Find("script").Each(func(_ int, s *goquery.Selection) {
		roots = append(roots, jsonRoots(s.Text())...)
	})
	for _, root := range roots {
		nodes, desc, err := findMedia(root, code)
		if err != nil || len(nodes) > 0 {
			return nodes, desc, err
		}
	}

	if doc.Find(`[data-media-type="GraphVideo"]`).Length() == 0 {
		src, _ := doc.Find("img.EmbeddedMediaImage").First().Attr("src")
		if u := cleanURL(src); isInstagramCDN(u) {
			caption := doc.Find(".Caption").First().Clone()
			caption.Find(".CaptionUsername, .CaptionComments").Remove()
			return []instagramMediaNode{{URL: u}}, strings.TrimSpace(caption.Text()), nil
		}
	}
	return nil, "", fmt.Errorf("instagram page returned no media nodes")
}

func fetchFromGraphQL(ctx context.Context, client *http.Client, code string) ([]instagramMediaNode, string, error) {
	variables, err := json.Marshal(map[string]any{
		"shortcode":                         code,
		"fetch_comment_count":               0,
		"fetch_related_profile_media_count": 0,
		"parent_comment_count":              nil,
	})
	if err != nil {
		return nil, "", err
	}
	form := url.Values{}
	form.Set("doc_id", instagramDocID)
	form.Set("variables", string(variables))
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://www.instagram.com/graphql/query", strings.NewReader(form.Encode()))
	if err != nil {
		return nil, "", err
	}
	request.Header.Set("User-Agent", instagramBrowserUA)
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Accept", "*/*")
	request.Header.Set("Accept-Language", "en-US,en;q=0.9")
	request.Header.Set("X-IG-App-ID", instagramAppID)
	request.Header.Set("Referer", "https://www.instagram.com/p/"+code+"/")
	body, _, err := instagramDo(client, request)
	if err != nil {
		return nil, "", err
	}
	var root any
	if err := json.Unmarshal(body, &root); err != nil {
		return nil, "", fmt.Errorf("instagram graphql: response is not JSON: %w", err)
	}
	nodes, desc, err := findMedia(root, code)
	if err == nil && len(nodes) == 0 {
		err = fmt.Errorf("instagram graphql returned no media nodes")
	}
	return nodes, desc, err
}

func jsonRoots(text string) []any {
	var roots []any
	for i := 0; i < len(text); {
		next := strings.IndexByte(text[i:], '{')
		if next < 0 {
			break
		}
		i += next
		dec := json.NewDecoder(strings.NewReader(text[i:]))
		var v any
		if dec.Decode(&v) == nil {
			roots = append(roots, v)
			i += int(dec.InputOffset())
		} else {
			i++
		}
	}
	for _, literal := range jsStringPattern.FindAllString(text, -1) {
		if !strings.Contains(literal, "shortcode_media") && !strings.Contains(literal, "gql_data") {
			continue
		}
		var decoded string
		if json.Unmarshal([]byte(literal), &decoded) != nil {
			continue
		}
		if start := strings.IndexByte(decoded, '{'); start >= 0 {
			var v any
			if json.NewDecoder(strings.NewReader(decoded[start:])).Decode(&v) == nil {
				roots = append(roots, v)
			}
		}
	}
	return roots
}

func findMedia(node any, code string) ([]instagramMediaNode, string, error) {
	var children []any
	switch v := node.(type) {
	case []any:
		children = v
	case map[string]any:
		nodes, desc, err := mediaFromObject(v, code)
		if err != nil || len(nodes) > 0 {
			return nodes, desc, err
		}
		for _, child := range v {
			children = append(children, child)
		}
	}
	for _, child := range children {
		nodes, desc, err := findMedia(child, code)
		if err != nil || len(nodes) > 0 {
			return nodes, desc, err
		}
	}
	return nil, "", nil
}

func mediaFromObject(m map[string]any, code string) ([]instagramMediaNode, string, error) {
	target, wrapped := m, false
	for _, key := range []string{"shortcode_media", "xdt_shortcode_media", "xig_polaris_media"} {
		if c, ok := m[key].(map[string]any); ok {
			target, wrapped = c, true
			break
		}
	}
	id := str(target["shortcode"])
	if id == "" {
		id = str(target["code"])
	}
	if id != code && !(id == "" && wrapped) {
		return nil, "", nil
	}
	if gated, ok := target["if_not_gated_logged_out"]; ok {
		product, isMap := gated.(map[string]any)
		if !isMap {
			if target["gating_ruling"] != nil {
				return nil, "", errRestricted
			}
			return nil, "", nil
		}
		target = product
	}

	items := []any{target}
	sidecar, _ := target["edge_sidecar_to_children"].(map[string]any)
	if edges, _ := sidecar["edges"].([]any); len(edges) > 0 {
		items = nil
		for _, e := range edges {
			if edge, ok := e.(map[string]any); ok {
				items = append(items, edge["node"])
			}
		}
	} else if carousel, _ := target["carousel_media"].([]any); len(carousel) > 0 {
		items = carousel
	}

	var nodes []instagramMediaNode
	for _, raw := range items {
		item, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		typename := str(item["__typename"])
		video := item["is_video"] == true || item["media_type"] == float64(2) ||
			typename == "GraphVideo" || typename == "XDTGraphVideo"
		var direct string
		if video {
			if direct = str(item["video_url"]); direct == "" {
				direct = largest(item["video_versions"])
			}
		} else {
			if direct = str(item["display_url"]); direct == "" {
				direct = largest(item["display_resources"])
			}
			if direct == "" {
				versions, _ := item["image_versions2"].(map[string]any)
				direct = largest(versions["candidates"])
			}
		}
		if direct = cleanURL(direct); isInstagramCDN(direct) {
			nodes = append(nodes, instagramMediaNode{URL: direct, IsVideo: video})
		}
	}

	var description string
	caption, _ := target["edge_media_to_caption"].(map[string]any)
	if edges, _ := caption["edges"].([]any); len(edges) > 0 {
		edge, _ := edges[0].(map[string]any)
		n, _ := edge["node"].(map[string]any)
		description = strings.TrimSpace(str(n["text"]))
	}
	if description == "" {
		if c, ok := target["caption"].(map[string]any); ok {
			description = strings.TrimSpace(str(c["text"]))
		} else {
			description = strings.TrimSpace(str(target["caption"]))
		}
	}
	return nodes, description, nil
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

func largest(v any) string {
	list, _ := v.([]any)
	best, bestSize := "", -1.0
	for _, raw := range list {
		c, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		w, _ := c["width"].(float64)
		h, _ := c["height"].(float64)
		if w == 0 {
			w, _ = c["config_width"].(float64)
			h, _ = c["config_height"].(float64)
		}
		u := str(c["url"])
		if u == "" {
			u = str(c["src"])
		}
		if u != "" && w*h > bestSize {
			best, bestSize = u, w*h
		}
	}
	return best
}

func cleanURL(s string) string {
	s = strings.ReplaceAll(s, `\u0026`, "&")
	s = strings.ReplaceAll(s, `\/`, "/")
	return html.UnescapeString(s)
}

func isInstagramCDN(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "https" || u.User != nil || (u.Port() != "" && u.Port() != "443") {
		return false
	}
	host := strings.ToLower(u.Hostname())
	for _, d := range []string{"cdninstagram.com", "fbcdn.net"} {
		if host == d || strings.HasSuffix(host, "."+d) {
			return true
		}
	}
	return false
}

func downloadInstagramMediaFile(ctx context.Context, dir string, idx int, node instagramMediaNode) (string, error) {
	ext := ".jpg"
	if node.IsVideo {
		ext = ".mp4"
	}
	client := *rapidhttp.GetHTTPClient()
	client.Timeout = 3 * time.Minute
	response, err := rapidhttp.Request(&client, rapidhttp.HTTPStruct{
		Method:  "GET",
		URL:     node.URL,
		Context: ctx,
		Headers: map[string]string{
			"User-Agent": instagramBrowserUA,
			"Referer":    instagramReferer,
			"Accept":     "*/*",
		},
	})
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("instagram media download failed: status %d", response.StatusCode)
	}

	path := filepath.Join(dir, fmt.Sprintf("media-%03d%s", idx, ext))
	out, err := os.Create(path)
	if err != nil {
		return "", err
	}
	defer out.Close()
	if _, err := io.Copy(out, response.Body); err != nil {
		os.Remove(path)
		return "", err
	}
	return path, nil
}
