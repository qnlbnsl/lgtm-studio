package contracts_test

import (
	"strings"
	"testing"
)

func TestWelcomeHistoryReconciliationIsWritten(t *testing.T) {
	t.Parallel()
	events := readLines(t, "events.proto")
	header := normalize(commentBefore(t, events, "syntax ="))
	requireWrittenRules(t, "events.proto", header, [][2]string{
		{"the runner compares Welcome with the counters it sent in that attempt's Hello",
			`welcome[^.]*(counters|numbers)[^.]*hello[^.]*(same|that) (attempt|stream)|welcome[^.]*(same|that) (attempt|stream)[^.]*hello[^.]*(counters|numbers)`},
		{"the mark is range-checked before arithmetic or any history change",
			`(check|validat)[^.]*mark[^.]*range[^.]*before[^.]*(adding|arithmetic)[^.]*chang[^.]*history`},
		{"ordinary replay accepts both endpoints from acknowledged through last",
			`(between|from) (the )?(runner's )?acknowledged(_event_number| number)? (and|through|to) (the )?(runner's )?last(_event_number| number)?[,]? (inclusive[,.]|with both endpoints included)|at least (the )?acknowledged(_event_number| number)[^.]*(at most|no greater than) (the )?last(_event_number| number)|acknowledged_event_number\s*(<=|≤)\s*mark\s*(<=|≤)\s*last_event_number`},
		{"ordinary replay validates needed retained rows, forgets the covered prefix, then replays the suffix",
			`validat[^.]*retained[^.]*(forget|discard)[^.]*(covered|at or below)[^.]*(replay|send)[^.]*(suffix|rest|remain)`},
		{"a mark above the last number discards retained events and advances next to mark plus one in one write",
			`(above|greater than) [^.]*last(_event_number| number)?[^.]*(delete|discard)[^.]*retained[^.]*next[^.]*mark[^.]*(plus one|\+\s*1)[^.]*one[^.]*write`},
		{"adoption validates retained events as for replay before deleting them",
			`(check|validat)[^.]*retained[^.]*as (for replay|a replay would|during replay)[^.]*before[^.]*(delet|discard)|before[^.]*(delet|discard)[^.]*retained[^.]*(check|validat)[^.]*as (for replay|a replay would|during replay)`},
		{"a bad retained row stops the runner and leaves its file unchanged",
			`(bad|invalid|failed) [^.]*row[^.]*stop[^.]*leav[^.]*file[^.]*unchanged|row[^.]*fails[^.]*stop[^.]*leav[^.]*file[^.]*unchanged`},
		{"a mark below the acknowledged number ends the stream and redials without applying it",
			`below[^.]*acknowledged(_event_number| number)?[^.]*ends?[^.]*stream[^.]*(dials? again|redial)[^.]*without[^.]*apply`},
		{"the retained floor is the first retained number or next when the queue is empty",
			`(retained )?floor[^.]*first retained number[^.]*or[^.]*next[^.]*(empty (retained )?queue|queue is empty)`},
		{"a missing history file starts empty when the key and identity are intact",
			`missing history[^.]*empty[^.]*(key and identity|identity and key)[^.]*intact|missing history[^.]*(key and identity|identity and key)[^.]*intact[^.]*empty`},
		{"history that cannot be read or is damaged still stops the runner with the existing log and exit status for each case",
			`(unreadable|cannot be read)[^.]*damaged[^.]*stop[^.]*\.\s*[^.]*(existing|same|current|present)[^.]*log[^.]*exit status[^.]*each|(?:unreadable|cannot be read)[^.]*damaged[^.]*stop[^.]*(existing|same|current|present)[^.]*log[^.]*exit status[^.]*each`},
		{"an approved, usable Welcome or approval by SetState prompts fresh Facts and HarnessesFound when numbers remain",
			`(approved[^.]*usable welcome|usable welcome[^.]*approv)[^.]*setstate[^.]*facts[^.]*harnessesfound[^.]*(numbers remain|numbers are available|available numbers|a number remains)`},
	})
	for _, obsolete := range []string{"incompatible welcome mark", "restore the real prefix", "enroll again", "rollback or indistinguishable runner history is outside"} {
		if strings.Contains(strings.ToLower(header), obsolete) {
			t.Errorf("events.proto still describes the retired rule %q", obsolete)
		}
	}
}

func TestLatestRunIsReadyAtAdmissionAndCallsBackOnlyOnce(t *testing.T) {
	t.Parallel()
	open := normalize(commentBefore(t, readLines(t, "link.proto"), "rpc Open("))
	requireWrittenRules(t, "LinkService.Open", open, [][2]string{
		{"the latest admitted run is ready at admission at or above its boundary minus one",
			`the latest admitted run is ready (at|on) admission (if|when) the committed (event )?mark is (at or (past|above)|at least) first_event_number\s*-\s*1[,.]`},
		{"the readiness callback runs only at a run's first transition to ready",
			`the server calls the readiness callback( (within|in) the transaction)? only on a run's first transition to ready\.`},
	})
}

func TestRemovalEndsReplayingStreamWithoutSendingACommand(t *testing.T) {
	t.Parallel()
	open := normalize(commentBefore(t, readLines(t, "link.proto"), "rpc Open("))
	requireWrittenRules(t, "LinkService.Open", open, [][2]string{
		{"removal ends a stream that is still replaying with the existing refusal and without a command",
			`on removal, the server ends a stream that is still replaying with failed_precondition and unknown_machine without (sending )?a command\.`},
		{"best-effort removal SetState goes only to a ready stream",
			`the server may send a best-effort setstate with approval_removed only to a ready stream before it ends (that|the) stream\.`},
	})
}
