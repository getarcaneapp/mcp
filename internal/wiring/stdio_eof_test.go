// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package wiring

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// notifyBuffer is a syncBuffer that reports each write on wrote.
type notifyBuffer struct {
	syncBuffer
	wrote chan struct{}
}

func (b *notifyBuffer) Write(p []byte) (int, error) {
	n, err := b.syncBuffer.Write(p)
	select {
	case b.wrote <- struct{}{}:
	default:
	}
	return n, err
}

// eofTransport is the transport over input (then EOF) with eofDrain, and
// what it writes.
func eofTransport(t *testing.T, input string, eofDrain time.Duration) (*mcp.IOTransport, *notifyBuffer) {
	t.Helper()
	out := &notifyBuffer{wrote: make(chan struct{}, 1)}
	tr, ok := NewStdioTransport(strings.NewReader(input), out, eofDrain).(*mcp.IOTransport)
	if !ok {
		t.Fatal("not an IOTransport")
	}
	return tr, out
}

// readToEOF reads the transport's stdin side as the SDK does, and reports
// what was passed once the EOF arrives.
func readToEOF(r io.Reader) <-chan string {
	got := make(chan string, 1)
	go func() {
		b, _ := io.ReadAll(r)
		got <- string(b)
	}()
	return got
}

// TestStdioTransport_EOF_WaitsForTheAnswersOwed: stdin's end reaches the
// SDK only once every request passed to it has its answer written, single
// or in a batch, whatever else the SDK writes meanwhile; lines the filter
// answers itself, notifications and a request the client cancelled are owed
// nothing, and the filter's own -32600 answer echoing the id of a request
// still owed does not answer that request.
func TestStdioTransport_EOF_WaitsForTheAnswersOwed(t *testing.T) {
	cancelled := `{"jsonrpc":"2.0","id":7,"method":"tools/call"}` + "\n" +
		`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":7}}` + "\n" +
		// A client's answer to the server is owed nothing; cancellations
		// naming no request cancel nothing.
		`{"jsonrpc":"2.0","id":"s1","result":{}}` + "\n" +
		`{"jsonrpc":"2.0","method":"notifications/cancelled","params":"x"}` + "\n" +
		`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":{}}}` + "\n"
	// The malformed last line is answered by the filter once every line
	// before it is passed: the test's cue that all are owed.
	input := initLine("2025-03-26") + "\n" + notified + "\n" +
		"[" + pingTwo + "," + notified + "]\n" + `{"jsonrpc":"2.0","id":3,"method":"ping"}` + "\n" +
		`{"jsonrpc":"2.0","id":3,"method":1}` + "\n" + cancelled + "{not json\n"
	tr, out := eofTransport(t, input, time.Minute)
	got := readToEOF(tr.Reader)
	for !strings.Contains(out.String(), "Parse error") {
		<-out.wrote
	}
	writes := []string{
		// Not answers: a request and a notification of the server's own, an
		// answer to nothing owed, and a write that is not JSON.
		`{"jsonrpc":"2.0","id":0,"method":"roots/list"}`,
		`{"jsonrpc":"2.0","method":"notifications/message","params":{}}`,
		`{"jsonrpc":"2.0","id":42,"result":{}}`,
		"\n",
		"[not json",
		`[{"jsonrpc":"2.0","id":"two","result":{}}]`,
		`{"jsonrpc":"2.0","id":0,"result":{}}`,
	}
	for _, w := range writes {
		if _, err := tr.Writer.Write([]byte(w + "\n")); err != nil {
			t.Fatal(err)
		}
		select {
		case passed := <-got:
			t.Fatalf("EOF after writing %s with id 3 owed; passed %q", w, passed)
		default:
		}
	}
	// Everything but id 3 is answered now: an EOF would come at once.
	select {
	case passed := <-got:
		t.Fatalf("EOF with id 3 owed; passed %q", passed)
	case <-time.After(100 * time.Millisecond):
	}
	if _, err := tr.Writer.Write([]byte(`{"jsonrpc":"2.0","id":3,"error":{"code":-32603,"message":"x"}}` + "\n")); err != nil {
		t.Fatal(err)
	}
	select {
	case passed := <-got:
		if !strings.Contains(passed, `"id":3`) || strings.Contains(passed, "not json") {
			t.Fatalf("passed %q", passed)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no EOF once every answer was written")
	}
	lines := strings.Split(out.String(), "\n")
	if refused := answers(t, lines[0]+"\n"+lines[1]); codeOf(refused[0]) != codeInvalidRequest || refused[0]["id"] != float64(3) || codeOf(refused[1]) != codeParseError {
		t.Fatalf("the filter's answers: %q", out.String())
	}
}

// TestStdioTransport_EOF_AtOnceWhenNothingIsOwed: an empty stdin, one with
// only notifications, and a transport built without a drain pass the EOF on
// at once.
func TestStdioTransport_EOF_AtOnceWhenNothingIsOwed(t *testing.T) {
	tests := []struct {
		name, input string
		drain       time.Duration
	}{
		{"empty", "", time.Hour},
		{"notifications only", notified + "\n[" + notified + "]\n", time.Hour},
		{"only malformed lines", "{x\n[]\n", time.Hour},
		{"no drain", ping + "\n", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tr, _ := eofTransport(t, tt.input, tt.drain)
			select {
			case <-readToEOF(tr.Reader):
			case <-time.After(5 * time.Second):
				t.Fatal("stdin's EOF was held back")
			}
		})
	}
}

// TestStdioTransport_EOF_WaitBounded: the wait for answers ends after the
// drain, with a warning, or at once when the transport is closed (a signal).
// Without a drain there is no wait to warn about.
func TestStdioTransport_EOF_WaitBounded(t *testing.T) {
	t.Run("no drain", func(t *testing.T) {
		log := captureLog(t)
		tr, _ := eofTransport(t, ping+"\n", 0)
		if passed := <-readToEOF(tr.Reader); passed != ping+"\n" {
			t.Fatalf("passed %q", passed)
		}
		if log.String() != "" {
			t.Fatalf("a transport without a drain logged %q", log.String())
		}
	})
	t.Run("drain", func(t *testing.T) {
		log := captureLog(t)
		tr, _ := eofTransport(t, ping+"\n", 20*time.Millisecond)
		select {
		case <-readToEOF(tr.Reader):
		case <-time.After(5 * time.Second):
			t.Fatal("the wait outlived its drain")
		}
		if !strings.Contains(log.String(), "left with calls still unanswered") {
			t.Fatalf("no warning: %q", log.String())
		}
	})
	t.Run("close", func(t *testing.T) {
		tr, _ := eofTransport(t, ping+"\n", time.Hour)
		got := readToEOF(tr.Reader)
		for range 2 { // Close twice: the SDK and the session may both close it.
			if err := tr.Reader.Close(); err != nil {
				t.Fatal(err)
			}
		}
		select {
		case <-got:
		case <-time.After(5 * time.Second):
			t.Fatal("Close did not end the wait")
		}
	})
}

// TestOwedAnswers_IsASet: an id passed again while owed is owed once (the
// SDK drops a duplicate of a request in flight without answering it), and
// forgetting one never owed changes nothing.
func TestOwedAnswers_IsASet(t *testing.T) {
	mustID := func(n float64) jsonrpc.ID { id, _ := jsonrpc.MakeID(n); return id }
	o := newOwedAnswers()
	o.add(mustID(1), mustID(1), mustID(2))
	o.forget(mustID(3), mustID(2))
	select {
	case <-o.idleCh():
		t.Fatal("idle with one request owed")
	default:
	}
	o.answered([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))
	select {
	case <-o.idleCh():
	default:
		t.Fatal("not idle once the request was answered")
	}
	o.answered([]byte("[not json")) // nothing owed: not even decoded
}

// TestNewStdioTransport_EOFWithACallInFlight runs a real server whose
// handler is still running when stdin ends: its answer is written, then the
// session ends.
func TestNewStdioTransport_EOFWithACallInFlight(t *testing.T) {
	inR, inW := io.Pipe()
	var out syncBuffer
	server := mcp.NewServer(&mcp.Implementation{Name: "t", Version: "t"}, nil)
	entered, release, cancelled := make(chan struct{}), make(chan struct{}), make(chan struct{})
	mcp.AddTool(server, &mcp.Tool{Name: "slow"}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
		close(entered)
		select {
		case <-release:
		case <-ctx.Done():
			close(cancelled)
			return nil, nil, errors.New("cancelled at stdin's end")
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "done after EOF"}}}, nil, nil
	})
	done := make(chan error, 1)
	go func() { done <- server.Run(context.Background(), NewStdioTransport(inR, &out, time.Minute)) }()
	for _, line := range []string{initLine("2025-11-25"), notified, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"slow","arguments":{}}}`} {
		if _, err := io.WriteString(inW, line+"\n"); err != nil {
			t.Fatal(err)
		}
	}
	<-entered
	if err := inW.Close(); err != nil {
		t.Fatal(err)
	}
	// The SDK cancels the calls in flight as soon as it sees the EOF (the
	// old behavior): give it the time to, before releasing the call.
	select {
	case <-cancelled:
		t.Fatalf("stdin's end cancelled the call in flight: %q", out.String())
	case err := <-done:
		t.Fatalf("Run ended (%v) with the call in flight: %q", err, out.String())
	case <-time.After(200 * time.Millisecond):
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("Run = %v", err)
	}
	if !strings.Contains(out.String(), "done after EOF") {
		t.Fatalf("the call's answer is missing: %q", out.String())
	}
}

// TestNewStdioTransport_EOF_NotHeldByADuplicateID: stdin's end is not held
// for a duplicate of an id in flight, which the SDK drops without an answer.
func TestNewStdioTransport_EOF_NotHeldByADuplicateID(t *testing.T) {
	inR, inW := io.Pipe()
	out := &notifyBuffer{wrote: make(chan struct{}, 1)}
	server := mcp.NewServer(&mcp.Implementation{Name: "t", Version: "t"}, nil)
	entered, release := make(chan struct{}), make(chan struct{})
	mcp.AddTool(server, &mcp.Tool{Name: "slow"}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
		close(entered)
		<-release
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "slow done"}}}, nil, nil
	})
	done := make(chan error, 1)
	go func() { done <- server.Run(context.Background(), NewStdioTransport(inR, out, time.Hour)) }()
	write := func(lines ...string) {
		t.Helper()
		for _, l := range lines {
			if _, err := io.WriteString(inW, l+"\n"); err != nil {
				t.Fatal(err)
			}
		}
	}
	write(initLine("2025-11-25"), notified, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"slow","arguments":{}}}`)
	<-entered
	// The duplicate is dropped; ping 3, read after it, is answered once
	// the SDK has read (and dropped) it.
	write(`{"jsonrpc":"2.0","id":2,"method":"ping"}`, `{"jsonrpc":"2.0","id":3,"method":"ping"}`)
	for !strings.Contains(out.String(), `"id":3`) {
		<-out.wrote
	}
	if err := inW.Close(); err != nil {
		t.Fatal(err)
	}
	close(release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run = %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("stdin's end was held for the dropped duplicate")
	}
	if strings.Count(out.String(), `"id":2`) != 1 || !strings.Contains(out.String(), "slow done") {
		t.Fatalf("answers: %q", out.String())
	}
}

// TestNewStdioTransport_EOF_NotHeldBySubscriptionsListen: stdin's end is
// not held for a subscriptions/listen stream a client leaves open, which the
// SDK answers only when it is canceled or stdin ends.
func TestNewStdioTransport_EOF_NotHeldBySubscriptionsListen(t *testing.T) {
	sInR, cOutW := io.Pipe()
	cInR, sOutW := io.Pipe()
	seen := &notifyBuffer{wrote: make(chan struct{}, 1)}
	server := mcp.NewServer(&mcp.Implementation{Name: "t", Version: "t"}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: "x"}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{}, nil, nil
	})
	done := make(chan error, 1)
	go func() {
		done <- server.Run(context.Background(), NewStdioTransport(sInR, io.MultiWriter(sOutW, seen), time.Hour))
	}()
	client := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "1"}, &mcp.ClientOptions{
		ToolListChangedHandler: func(context.Context, *mcp.ToolListChangedRequest) {},
	})
	cs, err := client.Connect(t.Context(), &mcp.IOTransport{Reader: cInR, Writer: cOutW}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for !strings.Contains(seen.String(), "notifications/subscriptions/acknowledged") {
		<-seen.wrote
	}
	// The client goes away without canceling its stream.
	if err = cOutW.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err = <-done:
		if err != nil {
			t.Fatalf("Run = %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("stdin's end was held for the open subscriptions/listen")
	}
	_ = sOutW.Close()
	_ = cs.Close()
}

// heldWriter is a stdout whose reader is slow: a write stays in progress
// until release is closed, or, with an err, fails then.
type heldWriter struct {
	syncBuffer
	release chan struct{}
	err     error
}

func (w *heldWriter) Write(p []byte) (int, error) {
	<-w.release
	if w.err != nil {
		return 0, w.err
	}
	return w.syncBuffer.Write(p)
}

// TestStdioTransport_EOF_WaitsForTheWriteOfTheLastAnswer: the SDK sees
// stdin's end only once the write of the last answer is over, whether stdin
// ends before that write or in the middle of it, and also when it fails.
func TestStdioTransport_EOF_WaitsForTheWriteOfTheLastAnswer(t *testing.T) {
	const answer = `{"jsonrpc":"2.0","id":1,"result":{}}` + "\n"
	for _, tt := range []struct {
		name     string
		eofFirst bool
		err      error
		want     string
	}{
		{"stdin ends before the write", true, nil, answer},
		{"stdin ends during the write", false, nil, answer},
		{"the write fails", false, io.ErrClosedPipe, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := holdLastAnswer(t, tt.eofFirst, tt.err)
				synctest.Wait()
				select {
				case <-h.eof:
					t.Fatal("the SDK saw stdin's end with the answer half written")
				default:
				}
				close(h.out.release)
				synctest.Wait()
				select {
				case <-h.eof:
				default:
					t.Fatal("stdin's end was held once the write was over")
				}
				if got := h.out.String(); got != tt.want {
					t.Fatalf("stdout = %q, want %q", got, tt.want)
				}
			})
		})
	}
}

// heldAnswer is a transport whose only request is being answered on a
// stdout that does not take the answer yet.
type heldAnswer struct {
	tr  *mcp.IOTransport
	out *heldWriter
	// eof is closed when the SDK's side of stdin ends.
	eof chan struct{}
}

// holdLastAnswer passes one request to the SDK, then ends stdin and starts
// the write of its answer, in the order eofFirst says. Stdin's end is held
// for an hour at most. Called in a synctest bubble.
func holdLastAnswer(t *testing.T, eofFirst bool, err error) *heldAnswer {
	t.Helper()
	h := &heldAnswer{out: &heldWriter{release: make(chan struct{}), err: err}, eof: make(chan struct{})}
	tr, ok := NewStdioTransport(strings.NewReader(ping+"\n"), h.out, time.Hour).(*mcp.IOTransport)
	if !ok {
		t.Fatal("not an IOTransport")
	}
	h.tr = tr
	if _, readErr := io.ReadFull(tr.Reader, make([]byte, len(ping)+1)); readErr != nil {
		t.Fatal(readErr)
	}
	steps := []func(){
		func() {
			_, _ = io.Copy(io.Discard, tr.Reader)
			close(h.eof)
		},
		func() { _, _ = io.WriteString(tr.Writer, `{"jsonrpc":"2.0","id":1,"result":{}}`+"\n") },
	}
	if !eofFirst {
		slices.Reverse(steps)
	}
	for _, step := range steps {
		go step()
		synctest.Wait()
	}
	return h
}

// TestStdioTransport_EOF_AStuckStdoutDoesNotHoldItForever: a client that
// stops reading holds the write of the last answer, and with it stdin's end,
// for no longer than the drain, or until the transport is closed.
func TestStdioTransport_EOF_AStuckStdoutDoesNotHoldItForever(t *testing.T) {
	for _, closed := range []bool{false, true} {
		t.Run(fmt.Sprintf("closed=%v", closed), func(t *testing.T) {
			log := captureLog(t)
			synctest.Test(t, func(t *testing.T) {
				h := holdLastAnswer(t, true, nil)
				defer close(h.out.release)
				if closed {
					if err := h.tr.Reader.Close(); err != nil {
						t.Fatal(err)
					}
				} else {
					time.Sleep(time.Hour - time.Nanosecond)
					synctest.Wait()
					select {
					case <-h.eof:
						t.Fatal("stdin's end came before the drain was over")
					default:
					}
					time.Sleep(time.Nanosecond)
				}
				synctest.Wait()
				select {
				case <-h.eof:
				default:
					t.Fatal("stdin's end is still held")
				}
			})
			if strings.Contains(log.String(), `msg="stdin closed: left with calls still unanswered" waited=1h0m0s`) == closed {
				t.Fatalf("closed %v, log %q", closed, log.String())
			}
		})
	}
}

// TestOwedAnswers_AWriteThatAnswersNothing: a write that began with nothing
// owed holds nothing, even when a request comes and is canceled meanwhile.
func TestOwedAnswers_AWriteThatAnswersNothing(t *testing.T) {
	id, _ := jsonrpc.MakeID(float64(1))
	o := newOwedAnswers()
	idle := func() bool {
		select {
		case <-o.idleCh():
			return true
		default:
			return false
		}
	}
	o.writing([]byte(`{"jsonrpc":"2.0","method":"notifications/message"}`))
	if !idle() {
		t.Fatal("busy with nothing owed")
	}
	o.add(id)
	if idle() {
		t.Fatal("idle with a request owed")
	}
	o.forget(id) // canceled while the notification is still being written
	if !idle() {
		t.Fatal("a write that answers nothing is waited for")
	}
	o.add(id)
	o.written()
	if idle() {
		t.Fatal("idle with a request owed, once the notification is written")
	}
	o.writing([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))
	if idle() {
		t.Fatal("idle while its answer is written")
	}
	o.written()
	if !idle() {
		t.Fatal("busy once its answer is written")
	}
}
