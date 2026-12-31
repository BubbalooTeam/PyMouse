package medias

import (
	"pymouse/pymouse/client"
	"pymouse/pymouse/helpers/telegram"
	"pymouse/pymouse/middlewares"
	"pymouse/pymouse/modules/medias/instagram"
	"pymouse/pymouse/modules/medias/tiktok"
	"pymouse/pymouse/modules/medias/youtube"
	"regexp"

	"github.com/mymmrac/telego/telegohandler"
)

func LoadModule(bS *client.BotStruct) {
	middlewares.Control.RegisterModule("medias", "Medias", true, middlewares.Control.WithSubmodules(
		middlewares.Control.Submodule("YouTube", middlewares.Control.WithCommands("ytdl")),
		middlewares.Control.Submodule("TikTok", middlewares.Control.WithCommands("tiktok")),
		middlewares.Control.Submodule("Instagram", middlewares.Control.WithCommands("instagram")),
	))
	middlewares.Media.Register("tiktok", "TikTok", true)
	middlewares.Media.Register("instagram", "Instagram", true)
	middlewares.Help.RegisterHelp("Medias", middlewares.Help.WithSubmodules("YouTube", "TikTok", "Instagram"))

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
				telegram.Media("tiktok"),
			),
		),
	)
	bS.Handler.Handle(instagram.InstagramDLHandler,
		telegohandler.Or(
			telegohandler.And(
				telegram.DisableAbleHandle("medias", "instagram.instagram"),
				telegram.Command("instagram", bS.Client.Username()),
			),
			telegohandler.And(
				telegohandler.TextMatches(regexp.MustCompile(`(?i)^\s*https?://(?:www\.)?instagram\.com/(?:p|reel|reels|tv|share)/[\w-]+[^\s<>]*\s*$`)),
				telegram.Media("instagram"),
			),
		),
	)
	bS.Handler.Handle(youtube.YouTubeScrollCallbackHandler,
		telegohandler.And(telegohandler.CallbackDataMatches(regexp.MustCompile(`YouTubeScroll\|(.*)$`)), telegram.DisableAbleHandle("medias", "youtube.ytdl")))
	bS.Handler.Handle(youtube.YouTubeACallHandler,
		telegohandler.And(telegohandler.CallbackDataMatches(regexp.MustCompile(`yt\|(.*)$`)), telegram.DisableAbleHandle("medias", "youtube.ytdl")))
}
