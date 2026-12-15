package main

import (
	"encoding/json"
	"strings"
	"testing"

	"app/src/api/discord"
	"app/src/forum"
	"app/src/model"
	"app/src/setup"
	"app/src/utils/config"
)

// Every operations alert goes out with mention parsing disabled. The alert text
// is built from Kitsu names, and a Task Type or Production name can carry
// @everyone, @here or role syntax that would ping the whole channel.
func TestOpsAlertsSuppressMentions(t *testing.T) {
	t.Setenv("DISCORD_WEBHOOK_URL", "")
	db := opsAlertTestDB(t)
	project := model.Project{KitsuProjectID: "p1", Name: "@everyone <@&123456789012345678> Prod", Language: "en"}
	if err := model.SetSettingWithError(db, setup.AppOpsAlertChannelIDSettingKey, "111222333444555666"); err != nil {
		t.Fatal(err)
	}
	oldStats := setup.Stats
	setup.Stats = &setup.RuntimeStats{}
	oldChannel := sendOpsChannelMessage
	oldDM := openOpsDMChannel
	t.Cleanup(func() {
		setup.Stats = oldStats
		sendOpsChannelMessage = oldChannel
		openOpsDMChannel = oldDM
	})
	var sent []discord.Payload
	sendOpsChannelMessage = func(botToken, channelID string, payload discord.Payload) discord.SendResult {
		sent = append(sent, payload)
		return discord.SendResult{MessageID: "ops-msg"}
	}
	conf := config.Config{}
	conf.Discord.BotToken = "bot-token"

	notifyProductionStall(conf, db, project, 3)
	notifyProductionFetchFailure(conf, db, project, 4)
	notifyProductionMissing(conf, db, project)
	notifyUnroutedTaskType(conf, db, forum.UnroutedTaskType{
		ProductionID: project.KitsuProjectID, ProductionName: project.Name,
		TaskTypeID: "tt-anim", TaskTypeName: "@here <@&123456789012345678> Animation",
	})

	if len(sent) != 4 {
		t.Fatalf("delivered %d ops alerts, want one per notice", len(sent))
	}
	for i, payload := range sent {
		if payload.AllowedMentions == nil {
			t.Fatalf("alert %d carries no allowed_mentions, so Discord pings every mention in it", i)
		}
		if len(payload.AllowedMentions.Parse) != 0 || len(payload.AllowedMentions.Users) != 0 || len(payload.AllowedMentions.Roles) != 0 {
			t.Fatalf("alert %d allows a mention: %+v", i, *payload.AllowedMentions)
		}
		body, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(body), `"allowed_mentions":{"parse":[]}`) {
			t.Fatalf("alert %d does not suppress mentions on the wire: %s", i, body)
		}
		if strings.Contains(string(body), `"users"`) || strings.Contains(string(body), `"roles"`) {
			t.Fatalf("alert %d whitelists a user or role mention: %s", i, body)
		}
	}
	// The review case: the Task Type name still reads as a mention, and only
	// the disabled parsing keeps it from pinging.
	if content := sent[3].Content; !strings.Contains(content, "@here") {
		t.Fatalf("the notice did not carry the Task Type name as written: %q", content)
	}
}
