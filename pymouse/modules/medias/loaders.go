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
	for _, command := range []string{"ytdl", "tiktok"} {
		middlewares.Control.RegisterCommand("medias", command, "/"+command, true)
	}
	middlewares.Media.Register("tiktok", "TikTok", true)
	middlewares.Help.RegisterHelp("Medias", middlewares.Help.WithSubmodules("YouTube", "TikTok"))

	bS.Handler.Handle(youtube.YouTubeDLHandler,
		telegohandler.And(
			telegram.Command("ytdl", bS.Client.Username()),
			telegram.DisableAbleHandle("medias", "ytdl"),
		),
	)
	bS.Handler.Handle(tiktok.TikTokDLHandler,
		telegohandler.Or(
			telegohandler.And(
				telegram.DisableAbleHandle("medias", "tiktok"),
				telegram.Command("tiktok", bS.Client.Username()),
			),
			telegohandler.And(
				telegohandler.TextMatches(regexp.MustCompile(`(?i)^\s*https?://(?:www\.|vt\.)?tiktok\.com/[^\s<>]+\s*$`)),
				telegram.Media("tiktok"),
			),
		),
	)
	bS.Handler.Handle(youtube.YouTubeScrollCallbackHandler, telegohandler.CallbackDataMatches(regexp.MustCompile(`YouTubeScroll\|(.*)$`)))
	bS.Handler.Handle(youtube.YouTubeACallHandler, telegohandler.CallbackDataMatches(regexp.MustCompile(`yt\|(.*)$`)))
}
