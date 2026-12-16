package repositories

import (
	"context"
	"strings"

	"pymouse/pymouse/database"
	"pymouse/pymouse/database/models"

	"github.com/sirupsen/logrus"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
)

func GetAllChats() []models.ChatsInformations {
	chatsCollection := database.NewMongoCollection("chats")
	cursor, err := chatsCollection.FindAll(bson.M{})
	if err != nil {
		logrus.Errorf("Failed to retrieve chats: %v", err)
		return nil
	}
	defer cursor.Close(context.Background())

	var chats []models.ChatsInformations
	if err := cursor.All(context.Background(), &chats); err != nil {
		logrus.Errorf("Failed to decode chats: %v", err)
		return nil
	}
	return chats
}

func FindChat(ChatID int64) (CI *models.ChatsInformations) {
	ChatsCollection := database.NewMongoCollection("chats")
	defaultChat := &models.ChatsInformations{
		ChatID: ChatID,
	}
	err := ChatsCollection.FindOne(bson.M{"chat_id": ChatID}).Decode(&CI)
	if err == mongo.ErrNoDocuments {
		CI = nil
	} else if err != nil {
		logrus.Error(err)
		CI = defaultChat
	}
	return CI
}

func UpdateChat(ChatID int64, Username string, ChatTitle string) {
	ChatsCollection := database.NewMongoCollection("chats")
	CI := FindChat(ChatID)

	if CI != nil {
		if CI.Username == Username && CI.ChatTitle == ChatTitle {
			return
		}
		CI.Username = Username
		CI.ChatTitle = ChatTitle
	} else {
		CI = &models.ChatsInformations{
			ChatID:    ChatID,
			Username:  Username,
			ChatTitle: ChatTitle,
		}
	}
	err := ChatsCollection.UpdateOne(bson.M{"chat_id": ChatID}, CI)
	if err != nil {
		logrus.Errorf("%v - %d", err, ChatID)
		return
	}
	logrus.Infof("%d - %s, Updated with successfully!", ChatID, ChatTitle)
}

func GetChatBigBenTimezone(ChatID int64) string {
	chat := FindChat(ChatID)
	if chat == nil || strings.TrimSpace(chat.Settings.BigBenTimezone) == "" {
		return ""
	}
	return strings.TrimSpace(chat.Settings.BigBenTimezone)
}

func SetChatBigBenTimezone(ChatID int64, timezone string) bool {
	ChatsCollection := database.NewMongoCollection("chats")
	err := ChatsCollection.UpdateOne(
		bson.M{"chat_id": ChatID},
		bson.M{"$set": bson.M{"settings.bigben-timezone": timezone}},
	)
	if err != nil {
		logrus.Errorf("Failed to set BIG BEN timezone for chat %d: %v", ChatID, err)
		return false
	}
	return true
}
