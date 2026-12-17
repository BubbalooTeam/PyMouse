package broadcast

import (
	"strings"
	"sync"
	"unicode/utf16"

	"github.com/mymmrac/telego"
	"pymouse/pymouse/helpers/utils"
)

type job struct {
	mu       sync.Mutex
	ownerID  int64
	body     string
	entities []telego.MessageEntity
	started  bool
	done     bool
	cancel   func()
}

var jobs sync.Map

func textAndEntities(msg *telego.Message) (string, []telego.MessageEntity) {
	if msg == nil {
		return "", nil
	}
	if msg.Text != "" {
		return msg.Text, msg.Entities
	}
	return msg.Caption, msg.CaptionEntities
}

func payload(update telego.Update) (string, []telego.MessageEntity) {
	msg := update.Message
	if msg.ReplyToMessage != nil {
		if text, entities := textAndEntities(msg.ReplyToMessage); strings.TrimSpace(text) != "" {
			return text, entities
		}
	}
	text := utils.GetArgs(update)
	if strings.TrimSpace(text) == "" || msg.Text == "" {
		return strings.TrimSpace(text), nil
	}
	prefixBytes := len(msg.Text) - len(text)
	if prefixBytes < 0 || prefixBytes > len(msg.Text) {
		return strings.TrimSpace(text), nil
	}
	prefixUnits := len(utf16.Encode([]rune(msg.Text[:prefixBytes])))
	entities := make([]telego.MessageEntity, 0, len(msg.Entities))
	for _, entity := range msg.Entities {
		start := entity.Offset
		end := entity.Offset + entity.Length
		if end <= prefixUnits {
			continue
		}
		if start < prefixUnits {
			start = prefixUnits
		}
		entity.Offset = start - prefixUnits
		entity.Length = end - start
		entities = append(entities, entity)
	}
	return text, entities
}
