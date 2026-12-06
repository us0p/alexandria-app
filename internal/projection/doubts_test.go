package projection_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/cache"
	"github.com/us0p/alexandria-app/internal/doubt"
	"github.com/us0p/alexandria-app/internal/eventlog"
	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/projection"
)

// doubtTables are the tables projection.Doubts creates.
var doubtTables = []string{"doubts"}

func TestDoubtLifecycle(t *testing.T) {
	h := newReviewHarness(t)
	ctx := t.Context()
	put(h, library.ScanAppliedKind, library.ScanApplied{Notes: []library.NoteFacts{facts("a.md", "h")}})

	snap := &doubt.Snapshot{Prompt: "Q?", Answer: "R", Correction: "C"}
	d1 := put(h, doubt.CreatedKind, doubt.Created{Text: "  Por que?  ", NotePath: "a.md", Topics: []string{"go", "x"}, QuestionID: "q1", Snapshot: snap})
	d2 := put(h, doubt.CreatedKind, doubt.Created{Text: "Sem ligação"})

	open, resolved, err := projection.DoubtCounts(ctx, h.db())
	if err != nil || open != 2 || resolved != 0 {
		t.Fatalf("counts = %d, %d, %v", open, resolved, err)
	}
	ds, err := projection.DoubtsIn(ctx, h.db(), doubt.Open)
	if err != nil || len(ds) != 2 || ds[0].ID != d2 || ds[1].ID != d1 {
		t.Fatalf("open doubts (newest first) = %+v, %v", ds, err)
	}
	got := ds[1]
	if got.Text != "Por que?" || got.NotePath != "a.md" || !slices.Equal(got.Topics, []string{"go", "x"}) || got.QuestionID != "q1" ||
		got.Snapshot != *snap || got.State != doubt.Open || got.Answer != nil || got.CreatedAtNS == 0 {
		t.Errorf("doubt = %+v", got)
	}
	if ds[0].NotePath != "" || len(ds[0].Topics) != 0 || ds[0].QuestionID != "" || !ds[0].Snapshot.Empty() {
		t.Errorf("unlinked doubt = %+v", ds[0])
	}
	h.checkRebuild("created")

	// Edit replaces text and Note link, keeps the Question and snapshot.
	put(h, doubt.EditedKind, doubt.Edited{DoubtID: d1, Text: "Como?", NotePath: "b.md", Topics: []string{"y"}})
	got, ok, _ := projection.DoubtByID(ctx, h.db(), d1)
	if !ok || got.Text != "Como?" || got.NotePath != "b.md" || !slices.Equal(got.Topics, []string{"y"}) || got.QuestionID != "q1" || got.Snapshot != *snap {
		t.Errorf("after edit: %+v", got)
	}

	// An answer, then another one replaces it.
	put(h, doubt.AnswerRecordedKind, doubt.AnswerRecorded{DoubtID: d1, Text: "Primeira", Model: "m"})
	put(h, doubt.AnswerRecordedKind, doubt.AnswerRecorded{DoubtID: d1, Text: "Segunda", Searched: true, Model: "m2",
		Sources: []doubt.Source{{Title: "A", URL: "https://a"}}})
	got, _, _ = projection.DoubtByID(ctx, h.db(), d1)
	if got.Answer == nil || got.Answer.Text != "Segunda" || !got.Answer.Searched || got.Answer.Model != "m2" ||
		len(got.Answer.Sources) != 1 || got.Answer.Sources[0].URL != "https://a" {
		t.Errorf("answer = %+v", got.Answer)
	}
	h.checkRebuild("edit and answer")

	// Resolve moves it between the lists; reopen brings it back.
	put(h, doubt.ResolvedKind, doubt.StateChanged{DoubtID: d1})
	open, resolved, _ = projection.DoubtCounts(ctx, h.db())
	if open != 1 || resolved != 1 {
		t.Errorf("counts after resolve = %d, %d", open, resolved)
	}
	if rs, _ := projection.DoubtsIn(ctx, h.db(), doubt.Resolved); len(rs) != 1 || rs[0].ID != d1 || rs[0].Answer == nil {
		t.Errorf("resolved = %+v", rs)
	}
	put(h, doubt.ReopenedKind, doubt.StateChanged{DoubtID: d1})
	if open, resolved, _ = projection.DoubtCounts(ctx, h.db()); open != 2 || resolved != 0 {
		t.Errorf("counts after reopen = %d, %d", open, resolved)
	}

	// A renamed Note keeps its Doubts; a removed one leaves the link.
	put(h, library.ScanAppliedKind, library.ScanApplied{Renamed: []library.Rename{{From: "b.md", To: "z.md"}}, Notes: []library.NoteFacts{facts("z.md", "h")}})
	if got, _, _ = projection.DoubtByID(ctx, h.db(), d1); got.NotePath != "z.md" {
		t.Errorf("after rename: %q", got.NotePath)
	}
	put(h, library.ScanAppliedKind, library.ScanApplied{Removed: []string{"z.md"}})
	if got, _, _ = projection.DoubtByID(ctx, h.db(), d1); got.NotePath != "z.md" {
		t.Errorf("after the Note was removed: %q", got.NotePath)
	}

	// Delete removes it; later events for it change nothing.
	put(h, doubt.DeletedKind, doubt.Deleted{DoubtID: d1})
	put(h, doubt.EditedKind, doubt.Edited{DoubtID: d1, Text: "fantasma"})
	put(h, doubt.ResolvedKind, doubt.StateChanged{DoubtID: d1})
	put(h, doubt.AnswerRecordedKind, doubt.AnswerRecorded{DoubtID: d1, Text: "fantasma"})
	if _, ok, _ := projection.DoubtByID(ctx, h.db(), d1); ok {
		t.Error("deleted doubt is back")
	}
	if open, resolved, _ = projection.DoubtCounts(ctx, h.db()); open != 1 || resolved != 0 {
		t.Errorf("counts after delete = %d, %d", open, resolved)
	}
	h.checkRebuild("delete")
}

func TestDoubtEventsWithNoTextAreSkipped(t *testing.T) {
	h := newReviewHarness(t)
	id := put(h, doubt.CreatedKind, doubt.Created{Text: "ok"})
	put(h, doubt.CreatedKind, doubt.Created{Text: " \n "})
	put(h, doubt.EditedKind, doubt.Edited{DoubtID: id, Text: ""})
	put(h, doubt.AnswerRecordedKind, doubt.AnswerRecorded{DoubtID: id, Text: "  "})
	ds, err := projection.DoubtsIn(t.Context(), h.db(), doubt.Open)
	if err != nil || len(ds) != 1 || ds[0].Text != "ok" || ds[0].Answer != nil {
		t.Errorf("doubts = %+v, %v", ds, err)
	}
	h.checkRebuild("malformed events")
}

// twoDeviceDoubts has a Library whose log holds two other devices' events,
// written the way a sync would bring them, next to this device's own.
type twoDeviceDoubts struct {
	lib string
	log *eventlog.Log
}

const (
	doubtDeviceX = "0194b3a0-0000-7000-8000-0000000000d1"
	doubtDeviceY = "0194b3a0-0000-7000-8000-0000000000d2"
)

func doubtEvent[T any](t *testing.T, k eventlog.Kind[T], device string, seq int, at string, payload T) eventlog.Event {
	t.Helper()
	d, err := k.Draft(payload)
	if err != nil {
		t.Fatal(err)
	}
	when, err := time.Parse(time.RFC3339, at)
	if err != nil {
		t.Fatal(err)
	}
	return eventlog.Event{
		ID:     fmt.Sprintf("0194b3a0-0000-7000-%s-%s%08d", device[len(device)-4:], device[len(device)-4:], seq),
		Device: device, Seq: uint64(seq), At: when, Type: d.Type, V: d.V, Data: d.Data,
	}
}

func writeDevice(t *testing.T, lib, device string, events ...eventlog.Event) {
	t.Helper()
	dir := filepath.Join(eventlog.EventsDir(lib), device)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	var lines []byte
	for _, e := range events {
		line, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		lines = append(lines, append(line, '\n')...)
	}
	if err := os.WriteFile(filepath.Join(dir, "2026-12.jsonl"), lines, 0o600); err != nil {
		t.Fatal(err)
	}
}

func openDoubtCache(t *testing.T, lib string, log *eventlog.Log) *cache.Cache {
	t.Helper()
	c, _, err := cache.Open(t.Context(), cache.Config{
		BaseDir: t.TempDir(), Library: lib, LibraryID: log.LibraryID(), Source: log,
		Projectors: []cache.Projector{projection.Notes{}, projection.Doubts{}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

// doubtState lists every Doubt, open and resolved, as text for comparing.
func doubtState(t *testing.T, c *cache.Cache) string {
	t.Helper()
	var out string
	for _, st := range []doubt.State{doubt.Open, doubt.Resolved} {
		ds, err := projection.DoubtsIn(t.Context(), c.DB(), st)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range ds {
			ans := "-"
			if d.Answer != nil {
				ans = fmt.Sprintf("%s/%v/%d", d.Answer.Text, d.Answer.Searched, len(d.Answer.Sources))
			}
			out += fmt.Sprintf("%s %s %q %q ans=%s\n", d.ID, d.State, d.Text, d.NotePath, ans)
		}
	}
	return out
}

func TestDoubtsConvergeAcrossDevices(t *testing.T) {
	lib := t.TempDir()
	created := doubtEvent(t, doubt.CreatedKind, doubtDeviceX, 1, "2026-12-01T10:00:00Z", doubt.Created{Text: "Original", NotePath: "a.md"})
	other := doubtEvent(t, doubt.CreatedKind, doubtDeviceX, 2, "2026-12-01T10:05:00Z", doubt.Created{Text: "Outra"})
	id, otherID := created.ID, other.ID

	// Device X works offline: edits, resolves and gets an answer.
	writeDevice(t, lib, doubtDeviceX,
		created, other,
		doubtEvent(t, doubt.EditedKind, doubtDeviceX, 3, "2026-12-01T11:00:00Z", doubt.Edited{DoubtID: id, Text: "Editada em X", NotePath: "a.md"}),
		doubtEvent(t, doubt.ResolvedKind, doubtDeviceX, 4, "2026-12-01T12:00:00Z", doubt.StateChanged{DoubtID: id}),
		doubtEvent(t, doubt.AnswerRecordedKind, doubtDeviceX, 5, "2026-12-01T13:00:00Z", doubt.AnswerRecorded{DoubtID: id, Text: "Resposta de X", Searched: true,
			Sources: []doubt.Source{{URL: "https://x"}}}),
	)
	// Device Y edits the same Doubt at the very same instant as X's later
	// edit, deletes the other one, and reopens the first.
	writeDevice(t, lib, doubtDeviceY,
		doubtEvent(t, doubt.EditedKind, doubtDeviceY, 1, "2026-12-01T11:00:00Z", doubt.Edited{DoubtID: id, Text: "Editada em Y", NotePath: "b.md"}),
		doubtEvent(t, doubt.DeletedKind, doubtDeviceY, 2, "2026-12-01T12:30:00Z", doubt.Deleted{DoubtID: otherID}),
		doubtEvent(t, doubt.ReopenedKind, doubtDeviceY, 3, "2026-12-01T14:00:00Z", doubt.StateChanged{DoubtID: id}),
	)
	log, err := eventlog.Open(eventlog.Config{Library: lib, ConfigDir: t.TempDir(), Clock: &stepClock{t: time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = log.Close() })
	c := openDoubtCache(t, lib, log)
	if _, err := c.CatchUp(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Y wins the tie at 11:00 (the greater device id), the reopen came after
	// the resolve, the answer survives, and the deleted one is gone.
	want := fmt.Sprintf("%s open \"Editada em Y\" \"b.md\" ans=Resposta de X/true/1\n", id)
	if got := doubtState(t, c); got != want {
		t.Errorf("state:\n%s\nwant:\n%s", got, want)
	}

	// This device resolves it and a fresh cache over the same log agrees,
	// which is what another device syncing the log would see.
	d, _ := doubt.ResolvedKind.Draft(doubt.StateChanged{DoubtID: id})
	if _, err := log.Append(d); err != nil {
		t.Fatal(err)
	}
	if _, err := c.CatchUp(t.Context()); err != nil {
		t.Fatal(err)
	}
	fresh := openDoubtCache(t, lib, log)
	if _, err := fresh.CatchUp(t.Context()); err != nil {
		t.Fatal(err)
	}
	wantResolved := fmt.Sprintf("%s resolved \"Editada em Y\" \"b.md\" ans=Resposta de X/true/1\n", id)
	if a, b := doubtState(t, c), doubtState(t, fresh); a != wantResolved || b != wantResolved {
		t.Errorf("incremental:\n%s\nrebuilt:\n%s\nwant:\n%s", a, b, wantResolved)
	}
}
