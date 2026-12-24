package linktest

import (
	"bytes"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

// The owner writes to a working lead, and the machine restarts twice: the second time while the automatic
// resume that carries the message is still before its first prompt. The next resume delivers the text and
// then the message with the picture, each once and in the owner's order.
func TestSurvivalMessagesAcrossTwoMachineRestarts(t *testing.T) {
	t.Parallel()
	const goal, text, described = "survival two restarts goal", "survival first message", "survival message with a picture"
	f := newSprintNineFixture(t, lifecycleOptions{process: true})
	f.plan9 = func(id string, start *linkv1.StartAgent, again bool) sprintNineConfig {
		config := f.base(id, start)
		if !again && openingGoal(start) == goal {
			config.Turns = [][]sprintNineAction{{nineMark("working"), nineWait("never")}}
		}
		return config
	}
	files := &stageTwoAttachmentFixture{sprintSevenFixture: f.sprintSevenFixture,
		files: lgtmv1connect.NewAttachmentServiceClient(f.server.HTTPClient, f.server.URL)}
	lead, first, _ := f.createLead(t, goal)
	f.waitMarker(t, first, "working")
	f.log.wait(t, sprintSixWait, "the lead to work on its goal", lead, lifecycleWorking)
	f.release(t, first, "hold-steer")
	if _, err := f.message(t, lead, text); err != nil {
		t.Fatal(err)
	}
	f.waitMarker(t, first, "steer-held")
	picture := stageTwoSampleAttachments(t)[0]
	sent, err := files.sendFiles(t, lead, described, files.upload(t, lead, picture).GetId())
	if err != nil {
		t.Fatal(err)
	}

	f.restartMachine(t, []string{lifecyclePromptWrite}, first)
	second := f.nextStart(t, lead, 1)
	if call := f.proc.waitHeld(t, lifecyclePromptWrite, 1); call.ID != second {
		t.Fatal("The automatic resume did not pause before its first prompt.")
	}
	f.restartMachine(t, nil, second)
	third := f.nextStart(t, lead, 2)
	f.waitThread(t, lead, "the turn of the message with the picture", func(items []*webv1.ThreadItem) bool {
		item := sprintSixItem(items, sprintSixUser(described))
		return item.GetDelivery() == webv1.MessageDelivery_MESSAGE_DELIVERY_BEGAN_TURN
	})
	f.idle(t, lead)

	if calls := sprintSixCalls(f.journal(t, second), "session/prompt"); len(calls) != 0 {
		t.Fatal("The start that the second restart ended had prompted the agent.")
	}
	prompts := sprintSixCalls(f.journal(t, third), "session/prompt")
	if len(prompts) != 2 || !strings.HasSuffix(prompts[0].text(t), "\n\n"+survivalRepeatText+"\n"+text) {
		t.Fatalf("The resumed lead got %d prompts, want the fixed message with the first message and then the second message.", len(prompts))
	}
	blocks := attachmentPrompt(t, prompts[1])
	if len(blocks) != 3 || !strings.HasSuffix(blocks[0].Text, described) || blocks[2].Type != "image" || !bytes.Equal(blocks[2].Image, picture.data) {
		t.Fatalf("The second prompt holds %d blocks, want the message, the list of files and the picture.", len(blocks))
	}
	items := f.thread(t, lead)
	for want, delivery := range map[string]webv1.MessageDelivery{
		text: webv1.MessageDelivery_MESSAGE_DELIVERY_STEERED, described: webv1.MessageDelivery_MESSAGE_DELIVERY_BEGAN_TURN,
	} {
		shown := 0
		for _, item := range items {
			if sprintSixUser(want)(item) {
				shown++
				if item.GetDelivery() != delivery {
					t.Errorf("The thread shows %q as %v, want %v.", want, item.GetDelivery(), delivery)
				}
			}
		}
		if shown != 1 {
			t.Errorf("The thread shows %q %d times, want once.", want, shown)
		}
	}
	if item := sprintSixItem(items, sprintSixUser(described)); item.GetNumber() != sent.GetItem() || len(item.GetAttachments()) != 1 {
		t.Error("The message lost its picture in the thread.")
	}
	if waiting := scalar[int](t, f.db, "SELECT count(*) FROM agent_waiting_messages WHERE agent_id=$1", lead); waiting != 0 {
		t.Errorf("%d messages still wait.", waiting)
	}
}
