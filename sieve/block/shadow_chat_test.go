package block

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"sieve/sieve/domain"
)

// A chat takes an exchange after the last and nothing else: a block that is not
// an ai-block is refused, as is an id the chat already holds, and a refusal
// leaves the list as it was.
func TestShadowChat_AppendExchange(t *testing.T) {
	first := chatExchange("What is a chat?", "A list.")
	for _, tc := range []struct {
		name    string
		appends domain.SieveBlock
		refused bool
	}{
		{"an ai-block", chatExchange("And an exchange?", ""), false},
		{"a prose block", domain.NewSieveBlock(KindProse, "", map[string]interface{}{"content": "hello"}), true},
		{"an exchange the chat holds", first, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			chat := NewShadowChat("0198c1a0-0001-7000-8000-0000000000c1", []domain.SieveBlock{first}, NewRegistry())
			err := chat.AppendExchange(tc.appends)
			if (err != nil) != tc.refused {
				t.Fatalf("AppendExchange: %v, want refused %v", err, tc.refused)
			}
			want := []string{first.ID}
			if !tc.refused {
				want = append(want, tc.appends.ID)
			}
			if got := chat.BlockIDs(); fmt.Sprint(got) != fmt.Sprint(want) {
				t.Errorf("exchanges = %v, want %v", got, want)
			}
		})
	}
}

// A job in a chat is shown every exchange: a block is found among them by id,
// what precedes an exchange is every exchange asked before it, oldest first, and
// the chat is a conversation whatever is asked. The whole chat says nothing of
// its own, and the view is a copy a later change to the chat does not reach.
func TestShadowChat_SnapshotForJobIsAChatView(t *testing.T) {
	const uuid = "0198c1a0-0001-7000-8000-0000000000c2"
	exchanges := []domain.SieveBlock{chatExchange("one", "1"), chatExchange("two", "2"), chatExchange("three", "")}
	chat := NewShadowChat(uuid, exchanges, NewRegistry())

	if _, _, ok := chat.SnapshotForJob("not-held"); ok {
		t.Error("a block the chat does not hold was snapshotted")
	}
	snap, view, ok := chat.SnapshotForJob(exchanges[2].ID)
	if !ok || snap.ID != exchanges[2].ID {
		t.Fatalf("SnapshotForJob = %+v, %v", snap, ok)
	}
	chat.PatchBlock(domain.SieveBlock{ID: exchanges[0].ID, Attrs: map[string]interface{}{"status": string(domain.BlockStatusError)}})

	for _, tc := range []struct {
		id      string
		earlier []domain.SieveBlock
	}{
		{exchanges[0].ID, nil},
		{exchanges[1].ID, exchanges[:1]},
		{exchanges[2].ID, exchanges[:2]},
		{"not-held", nil},
	} {
		earlier, conversation := view.ConversationBefore(tc.id)
		var want []string
		for _, e := range tc.earlier {
			want = append(want, e.ID)
		}
		if !conversation || fmt.Sprint(earlier) != fmt.Sprint(want) {
			t.Errorf("ConversationBefore(%s) = %v, %v; want %v, true", tc.id, earlier, conversation, want)
		}
	}
	if b, ok := view.Block(exchanges[1].ID); !ok || b.ID != exchanges[1].ID {
		t.Errorf("Block found %+v, %v", b, ok)
	}
	if _, ok := view.Block(""); ok {
		t.Error("an empty id was found")
	}
	if b, _ := view.Block(exchanges[0].ID); b.Status() != domain.BlockStatusComplete {
		t.Errorf("the view saw a change made after it was taken: status %s", b.Status())
	}
	if ctx := view.WholeContext(nil); !ctx.IsEmpty() {
		t.Errorf("the whole chat says %+v, want nothing", ctx)
	}
	if got, want := view.AddressOf(exchanges[1].ID), domain.NewLeafAddress(uuid, exchanges[1].ID); !got.Equal(want) || view.Container() != uuid {
		t.Errorf("AddressOf = %v, Container = %q", got, view.Container())
	}
}

// queuedExchange is an exchange asked and not yet answered, in status.
func queuedExchange(question string, status domain.BlockStatus) domain.SieveBlock {
	b := chatExchange(question, "")
	b.Attrs["status"] = string(status)
	return b
}

// A chat runs one answer at a time. An exchange is claimed only when no
// exchange is DISPATCHED and it is the earliest waiting; every exchange waiting
// directly after it joins its batch, the earlier ones FOLDED under the last's
// address and the last DISPATCHED. An exchange already folded into one the batch
// folds moves to the last with it, so no question drops out of the batch. An
// element of an answer is not queued.
func TestShadowChat_TryDispatchQueuesAndFolds(t *testing.T) {
	const uuid = "0198c1a0-0001-7000-8000-0000000000c3"
	for _, tc := range []struct {
		name     string
		statuses []domain.BlockStatus // per exchange, in order
		before   map[int]int          // exchange FOLDED into exchange, before the claim
		claim    int
		want     int                  // the exchange claimed, -1 for refused
		folded   []int                // exchanges FOLDED under want
		after    []domain.BlockStatus // statuses once claimed
	}{
		{"the first exchange claims alone", []domain.BlockStatus{domain.BlockStatusPending}, nil, 0, 0, nil,
			[]domain.BlockStatus{domain.BlockStatusDispatched}},
		{"a second is refused while the first runs", []domain.BlockStatus{domain.BlockStatusDispatched, domain.BlockStatusPending}, nil, 1, -1, nil,
			[]domain.BlockStatus{domain.BlockStatusDispatched, domain.BlockStatusPending}},
		{"two queued claim as one after an answer",
			[]domain.BlockStatus{domain.BlockStatusComplete, domain.BlockStatusPending, domain.BlockStatusPending}, nil, 1, 2, []int{1},
			[]domain.BlockStatus{domain.BlockStatusComplete, domain.BlockStatusFolded, domain.BlockStatusDispatched}},
		{"two queued claim as one after an error",
			[]domain.BlockStatus{domain.BlockStatusError, domain.BlockStatusPending, domain.BlockStatusPending}, nil, 1, 2, []int{1},
			[]domain.BlockStatus{domain.BlockStatusError, domain.BlockStatusFolded, domain.BlockStatusDispatched}},
		{"a later queued exchange waits for the earliest",
			[]domain.BlockStatus{domain.BlockStatusComplete, domain.BlockStatusPending, domain.BlockStatusPending}, nil, 2, -1, nil,
			[]domain.BlockStatus{domain.BlockStatusComplete, domain.BlockStatusPending, domain.BlockStatusPending}},
		{"a retried exchange does not reach past an answered turn",
			[]domain.BlockStatus{domain.BlockStatusPending, domain.BlockStatusComplete, domain.BlockStatusPending}, nil, 0, 0, nil,
			[]domain.BlockStatus{domain.BlockStatusDispatched, domain.BlockStatusComplete, domain.BlockStatusPending}},
		{"a batch reset by a restart folds into the next with its folded question",
			[]domain.BlockStatus{domain.BlockStatusComplete, domain.BlockStatusFolded, domain.BlockStatusPending, domain.BlockStatusPending}, map[int]int{1: 2}, 2, 3, []int{1, 2},
			[]domain.BlockStatus{domain.BlockStatusComplete, domain.BlockStatusFolded, domain.BlockStatusFolded, domain.BlockStatusDispatched}},
		{"a retried batch folds into a retried exchange after it with its folded question",
			[]domain.BlockStatus{domain.BlockStatusFolded, domain.BlockStatusPending, domain.BlockStatusPending, domain.BlockStatusComplete}, map[int]int{0: 1}, 1, 2, []int{0, 1},
			[]domain.BlockStatus{domain.BlockStatusFolded, domain.BlockStatusFolded, domain.BlockStatusDispatched, domain.BlockStatusComplete}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var exchanges []domain.SieveBlock
			for i, status := range tc.statuses {
				exchanges = append(exchanges, queuedExchange(fmt.Sprint("q", i), status))
			}
			for i, into := range tc.before {
				exchanges[i].Attrs[AnsweredByAttr] = domain.NewLeafAddress(uuid, exchanges[into].ID).String()
			}
			chat := NewShadowChat(uuid, exchanges, NewRegistry())
			got, ok := chat.TryDispatch(exchanges[tc.claim].ID, "job", time.Now())
			if ok != (tc.want >= 0) {
				t.Fatalf("TryDispatch claimed %v, want %v", ok, tc.want >= 0)
			}
			if ok && (got.ID != exchanges[tc.want].ID || got.StringAttr(DispatchedAtAttr) == "") {
				t.Errorf("claimed %s dispatchedAt %q, want %s stamped", got.ID, got.StringAttr(DispatchedAtAttr), exchanges[tc.want].ID)
			}
			blocks := chat.SnapshotBlocks()
			for i, b := range blocks {
				if b.Status() != tc.after[i] {
					t.Errorf("exchange %d status %s, want %s", i, b.Status(), tc.after[i])
				}
			}
			for _, i := range tc.folded {
				if got, want := blocks[i].StringAttr(AnsweredByAttr), domain.NewLeafAddress(uuid, exchanges[tc.want].ID).String(); got != want {
					t.Errorf("exchange %d answeredBy %q, want %q", i, got, want)
				}
			}
			if ok {
				var want []string
				for _, i := range append(tc.folded, tc.want) {
					want = append(want, exchanges[i].ID)
				}
				if got := chat.Batch(got.ID); fmt.Sprint(got) != fmt.Sprint(want) {
					t.Errorf("Batch = %v, want %v", got, want)
				}
			}
		})
	}

	t.Run("an answer element is claimed while its exchange runs", func(t *testing.T) {
		running := queuedExchange("draw it", domain.BlockStatusDispatched)
		el := domain.NewSieveBlock(KindProse, "", map[string]interface{}{"content": "x", "status": string(domain.BlockStatusPending)})
		running.SetElements(AnswerAttr, domain.Elements{el})
		chat := NewShadowChat(uuid, []domain.SieveBlock{running}, newTestRegistry(newFakeParentProc(KindAIBlock)))
		if _, ok := chat.TryDispatch(el.ID, "job", time.Now()); !ok {
			t.Error("an answer element was refused")
		}
	})
}

// The next run is the earliest exchange waiting, and there is none while one runs.
func TestShadowChat_NextQueued(t *testing.T) {
	waiting := queuedExchange("two", domain.BlockStatusPending)
	chat := NewShadowChat("0198c1a0-0001-7000-8000-0000000000c4",
		[]domain.SieveBlock{queuedExchange("one", domain.BlockStatusDispatched), waiting, queuedExchange("three", domain.BlockStatusPending)}, NewRegistry())
	if id, ok := chat.NextQueued(); ok {
		t.Errorf("NextQueued = %s while an exchange runs", id)
	}
	chat.PatchBlock(domain.SieveBlock{ID: chat.BlockIDs()[0], Attrs: map[string]interface{}{"status": string(domain.BlockStatusComplete)}})
	if id, ok := chat.NextQueued(); !ok || id != waiting.ID {
		t.Errorf("NextQueued = %s, %v; want %s", id, ok, waiting.ID)
	}
}

// The last exchange of a chat is run again when its job failed, timed out, was stopped or never ran;
// answered, being answered or answered with a later question it is refused. An exchange with a later
// question after it is refused whatever its status, as not the last.
func TestShadowChat_AdmitRetry(t *testing.T) {
	for _, tc := range []struct {
		status   domain.BlockStatus
		admitted bool
	}{
		{domain.BlockStatusError, true},
		{domain.BlockStatusTimeout, true},
		{domain.BlockStatusStopped, true},
		{domain.BlockStatusPending, true},
		{domain.BlockStatusComplete, false},
		{domain.BlockStatusDispatched, false},
		{domain.BlockStatusFolded, false},
	} {
		t.Run(string(tc.status), func(t *testing.T) {
			exchange := queuedExchange("Which is longest?", tc.status)
			last := NewShadowChat("0198c1a0-0001-7000-8000-0000000000c6", []domain.SieveBlock{exchange}, NewRegistry())
			if err := last.AdmitRetry(exchange.ID); (err == nil) != tc.admitted {
				t.Errorf("as the last exchange: AdmitRetry = %v, want admitted %v", err, tc.admitted)
			}
			later := chatExchange("And which is shortest?", "The Liffey.")
			earlier := NewShadowChat("0198c1a0-0001-7000-8000-0000000000c7", []domain.SieveBlock{exchange, later}, NewRegistry())
			if err := earlier.AdmitRetry(exchange.ID); !errors.Is(err, ErrNotLastExchange) {
				t.Errorf("with a later question: AdmitRetry = %v, want ErrNotLastExchange", err)
			}
		})
	}
}

// A settled batch reads back from its pointers: the batch is the folded
// exchanges then the last, the conversation before it stops short of them, and
// a folded exchange cannot be retried on its own.
func TestShadowChat_SettledBatch(t *testing.T) {
	const uuid = "0198c1a0-0001-7000-8000-0000000000c5"
	first := chatExchange("Name three rivers.", "Shannon, Liffey, Boyne.")
	folded := queuedExchange("Which is longest?", domain.BlockStatusPending)
	last := queuedExchange("And which is shortest?", domain.BlockStatusPending)
	chat := NewShadowChat(uuid, []domain.SieveBlock{first, folded, last}, NewRegistry())
	if _, ok := chat.TryDispatch(folded.ID, "job", time.Now()); !ok {
		t.Fatal("the queued batch was not claimed")
	}
	chat.PatchBlock(domain.SieveBlock{ID: last.ID, Attrs: map[string]interface{}{"status": string(domain.BlockStatusComplete)}})

	if err := chat.AdmitRetry(folded.ID); err == nil {
		t.Error("a folded exchange was admitted for retry")
	}
	if err := chat.AdmitRetry(last.ID); err == nil {
		t.Error("an answered exchange was admitted for retry")
	}
	_, view, _ := chat.SnapshotForJob(last.ID)
	chatView := view.(ChatView)
	if got, want := chatView.Batch(last.ID), []string{folded.ID, last.ID}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("Batch = %v, want %v", got, want)
	}
	if got := chatView.Batch(first.ID); fmt.Sprint(got) != fmt.Sprint([]string{first.ID}) {
		t.Errorf("Batch of an unfolded exchange = %v", got)
	}
	if earlier, _ := chatView.ConversationBefore(last.ID); fmt.Sprint(earlier) != fmt.Sprint([]string{first.ID}) {
		t.Errorf("ConversationBefore = %v, want only the first", earlier)
	}
}
