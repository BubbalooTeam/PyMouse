package medias

import (
	"pymouse/pymouse/client"
	"pymouse/pymouse/helpers/telegram"
	"pymouse/pymouse/middlewares"
	"pymouse/pymouse/modules/medias/tiktok"
	"pymouse/pymouse/modules/medias/youtube"
	"regexp"

	"github.com/mymmrac/telego/telegohandler"
)

func LoadModule(bS *client.BotStruct) {
	middlewares.Control.RegisterModule("medias", "Mídias", true)
	middlewares.Control.RegisterSubmodule("medias", "YouTube", "YouTube", true)
	middlewares.Control.RegisterSubmodule("medias", "TikTok", "TikTok", true)
	middlewares.Control.RegisterSubmoduleCommand("medias", "YouTube", "ytdl", "/ytdl", true)
	middlewares.Control.RegisterSubmoduleCommand("medias", "TikTok", "tiktok", "/tiktok", true)
	middlewares.Media.Register("tiktok", "TikTok", true)
	middlewares.Help.RegisterHelp("Medias", middlewares.Help.WithSubmodules("YouTube", "TikTok"))

	bS.Handler.Handle(youtube.YouTubeDLHandler,
		telegohandler.And(
			telegram.Command("ytdl", bS.Client.Username()),
			telegram.DisableAbleHandle("medias", "youtube.ytdl"),
		),
	)
	bS.Handler.Handle(tiktok.TikTokDLHandler,
		telegohandler.Or(
			telegohandler.And(
				telegram.DisableAbleHandle("medias", "tiktok.tiktok"),
				telegram.Command("tiktok", bS.Client.Username()),
			),
			telegohandler.And(
				telegohandler.TextMatches(regexp.MustCompile(`(?i)^\s*https?://(?:www\.|vt\.)?tiktok\.com/[^\s<>]+\s*$`)),
				telegram.DisableAbleHandle("medias", "tiktok.tiktok"),
				telegram.Media("tiktok"),
			),
		),
	)
	bS.Handler.Handle(youtube.YouTubeScrollCallbackHandler,
		telegohandler.And(telegohandler.CallbackDataMatches(regexp.MustCompile(`YouTubeScroll\|(.*)$`)), telegram.DisableAbleHandle("medias", "youtube.ytdl")))
	bS.Handler.Handle(youtube.YouTubeACallHandler,
		telegohandler.And(telegohandler.CallbackDataMatches(regexp.MustCompile(`yt\|(.*)$`)), telegram.DisableAbleHandle("medias", "youtube.ytdl")))
}
