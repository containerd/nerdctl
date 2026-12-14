/*
   Copyright The containerd Authors.

   Licensed under the Apache License, Version 2.0 (the "License");
   you may not use this file except in compliance with the License.
   You may obtain a copy of the License at

       http://www.apache.org/licenses/LICENSE-2.0

   Unless required by applicable law or agreed to in writing, software
   distributed under the License is distributed on an "AS IS" BASIS,
   WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
   See the License for the specific language governing permissions and
   limitations under the License.
*/

package logging

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"gotest.tools/v3/assert"

	containerd "github.com/containerd/containerd/v2/client"
	"github.com/containerd/containerd/v2/core/runtime/v2/logging"

	"github.com/containerd/nerdctl/v2/pkg/logging/loguri"
)

type MockDriver struct {
	processed      bool
	receivedStdout []string
	receivedStderr []string
}

func (m *MockDriver) Init(dataStore, ns, id string) error {
	return nil
}

func (m *MockDriver) PreProcess(ctx context.Context, dataStore string, config *logging.Config) error {
	return nil
}

func (m *MockDriver) Process(stdout <-chan string, stderr <-chan string) error {
	for line := range stdout {
		m.receivedStdout = append(m.receivedStdout, line)
	}
	for line := range stderr {
		m.receivedStderr = append(m.receivedStderr, line)
	}
	m.processed = true
	return nil
}

func (m *MockDriver) PostProcess() error {
	return nil
}

// SyncMockDriver implements SyncDriver, recording the entries written to it.
type SyncMockDriver struct {
	mu             sync.Mutex
	receivedStdout []string
	receivedStderr []string
}

func (m *SyncMockDriver) Init(dataStore, ns, id string) error { return nil }
func (m *SyncMockDriver) PreProcess(ctx context.Context, dataStore string, config *logging.Config) error {
	return nil
}
func (m *SyncMockDriver) Process(stdout <-chan string, stderr <-chan string) error {
	// Not used on the synchronous path (the logger calls WriteLogEntry instead),
	// but must satisfy the Driver interface.
	return nil
}
func (m *SyncMockDriver) PostProcess() error { return nil }
func (m *SyncMockDriver) WriteLogEntry(stream, line string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if stream == streamStdout {
		m.receivedStdout = append(m.receivedStdout, line)
	} else {
		m.receivedStderr = append(m.receivedStderr, line)
	}
	return nil
}

func TestLoggingProcessAdapter(t *testing.T) {
	// Will process a normal String to stdout and a bigger one to stderr
	normalString := generateRandomString(1024)

	// Generate 64KB of random text of bufio MaxScanTokenSize
	// https://github.com/containerd/nerdctl/issues/3343
	hugeString := generateRandomString(bufio.MaxScanTokenSize)

	// Prepare mock driver and logging config
	driver := &MockDriver{}
	stdoutBuffer := bytes.NewBufferString(normalString)
	stderrBuffer := bytes.NewBufferString(hugeString)
	config := &logging.Config{
		Stdout: stdoutBuffer,
		Stderr: stderrBuffer,
	}

	// Execute the logging process adapter
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var getContainerWaitMock ContainerWaitFunc = func(ctx context.Context, address string, config *logging.Config, outputSeen func() bool) (<-chan containerd.ExitStatus, error) {
		exitChan := make(chan containerd.ExitStatus, 1)
		time.Sleep(50 * time.Millisecond)
		exitChan <- containerd.ExitStatus{}
		return exitChan, nil
	}

	err := loggingProcessAdapter(ctx, driver, "testDataStore", "", getContainerWaitMock, config, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	// let bufio read the buffer
	time.Sleep(50 * time.Millisecond)

	// Verify that the driver methods were called
	if !driver.processed {
		t.Fatal("process should be processed")
	}

	// Verify that the driver received the expected data
	stdout := strings.Join(driver.receivedStdout, "\n")
	stderr := strings.Join(driver.receivedStderr, "\n")

	if stdout != normalString {
		t.Fatalf("stdout is %s, expected %s", stdout, normalString)
	}

	if stderr != hugeString {
		t.Fatalf("stderr is %s, expected %s", stderr, hugeString)
	}
}

// TestLoggingProcessAdapterTrailingChunk verifies that the logger forwards all
// of the container's output, including a final chunk that has no trailing
// newline, rather than holding that chunk back until something closes the
// stream. The container's stdio FIFOs are modelled with os.Pipe; closing the
// write end models the container exiting and containerd closing the FIFO.
// Regression test for https://github.com/containerd/nerdctl/issues/5006

// TestLoggingProcessAdapterTrailingChunk verifies that the logger forwards all
// of the container's output, including a final chunk that has no trailing
// newline, rather than holding that chunk back until something closes the
// stream. The container's stdio FIFOs are modelled with os.Pipe; closing the
// write end models the container exiting and containerd closing the FIFO.
// Regression test for https://github.com/containerd/nerdctl/issues/5006

// TestLoggingProcessAdapterWaitError verifies that the logger does not treat a
// Wait failure as a container exit. containerd's client delivers Wait RPC
// errors through the exit channel as a synthetic ExitStatus carrying an error;
// if the logger cancelled its readers on such a delivery, all logging would
// silently stop while the container keeps running — and, in the foreground
// attach path, wedge `nerdctl run` behind the no-longer-drained logger pipes.
// The logger must instead re-arm the wait and keep reading until a real exit
// arrives. Regression test for
// https://github.com/containerd/nerdctl/issues/5137
func TestLoggingProcessAdapterWaitError(t *testing.T) {
	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stderrR, stderrW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdoutR.Close()
	defer stderrR.Close()
	defer stderrW.Close()

	driver := &SyncMockDriver{}
	config := &logging.Config{
		Stdout: stdoutR,
		Stderr: stderrR,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// The first wait channel delivers a Wait RPC error (a synthetic exit); the
	// second delivers a real exit once the test has verified that logging
	// survived the first delivery.
	rearmed := make(chan struct{})
	realExitCh := make(chan containerd.ExitStatus, 1)
	var waitCalls int
	var getContainerWaitMock ContainerWaitFunc = func(ctx context.Context, address string, config *logging.Config, outputSeen func() bool) (<-chan containerd.ExitStatus, error) {
		waitCalls++
		if waitCalls == 1 {
			errChan := make(chan containerd.ExitStatus, 1)
			errChan <- *containerd.NewExitStatus(255, time.Time{}, errors.New("transient wait RPC failure"))
			return errChan, nil
		}
		close(rearmed)
		return realExitCh, nil
	}

	done := make(chan error, 1)
	go func() {
		done <- loggingProcessAdapter(ctx, driver, "testDataStore", "", getContainerWaitMock, config, nil, nil)
	}()

	if _, err := stdoutW.Write([]byte("before wait error\n")); err != nil {
		t.Fatal(err)
	}

	// The logger must re-arm the wait rather than cancel its readers.
	select {
	case <-rearmed:
	case <-time.After(30 * time.Second):
		t.Fatal("logger did not re-arm the container wait after the wait channel delivered an error")
	}

	// Output produced after the errored delivery must still be logged.
	if _, err := stdoutW.Write([]byte("after wait error\n")); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		driver.mu.Lock()
		got := strings.Join(driver.receivedStdout, "")
		driver.mu.Unlock()
		if strings.Contains(got, "after wait error") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("output written after the errored wait delivery was never logged; got stdout: %q", got)
		}
		time.Sleep(10 * time.Millisecond)
	}

	// A real exit must still terminate the logger. Close both write ends so
	// the stream readers finish via EOF: on Windows, cancelreader cannot
	// cancel a blocked pipe read, so the readers must not be left waiting on
	// an open pipe when the exit is delivered.
	stdoutW.Close()
	stderrW.Close()
	realExitCh <- containerd.ExitStatus{}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("logger did not terminate on the real container exit")
	}

	driver.mu.Lock()
	defer driver.mu.Unlock()
	stdout := strings.Join(driver.receivedStdout, "")
	if !strings.Contains(stdout, "before wait error") || !strings.Contains(stdout, "after wait error") {
		t.Fatalf("expected stdout to contain output from before and after the errored wait delivery, got: %q", stdout)
	}
}

func TestLoggingProcessAdapterTrailingChunk(t *testing.T) {
	const expected = "'Hello World!\nThere is no newline'"

	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdoutR.Close()
	stderrR, stderrW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stderrR.Close()

	driver := &MockDriver{}
	config := &logging.Config{
		Stdout: stdoutR,
		Stderr: stderrR,
	}

	// Write the container's output, including a trailing chunk without a newline,
	// then close the write ends to model the container exiting.
	if _, err := stdoutW.WriteString(expected); err != nil {
		t.Fatal(err)
	}
	stdoutW.Close()
	stderrW.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// getContainerWait never reports an exit here: completion is driven by the
	// FIFOs reaching EOF, as it usually is in practice.
	var getContainerWaitMock ContainerWaitFunc = func(ctx context.Context, address string, config *logging.Config, outputSeen func() bool) (<-chan containerd.ExitStatus, error) {
		return make(chan containerd.ExitStatus), nil
	}

	if err := loggingProcessAdapter(ctx, driver, "testDataStore", "", getContainerWaitMock, config, nil, nil); err != nil {
		t.Fatal(err)
	}

	if actual := strings.Join(driver.receivedStdout, ""); actual != expected {
		t.Fatalf("stdout is %q, expected %q", actual, expected)
	}
}

// TestLoggingProcessAdapterSyncTrailingChunk verifies the same trailing-chunk
// behaviour for a driver that writes synchronously (SyncDriver), which is the
// path that protects the final chunk from the container's abrupt teardown.
// Regression test for https://github.com/containerd/nerdctl/issues/5006
func TestLoggingProcessAdapterSyncTrailingChunk(t *testing.T) {
	const expected = "'Hello World!\nThere is no newline'"

	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdoutR.Close()
	stderrR, stderrW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stderrR.Close()

	driver := &SyncMockDriver{}
	config := &logging.Config{
		Stdout: stdoutR,
		Stderr: stderrR,
	}

	if _, err := stdoutW.WriteString(expected); err != nil {
		t.Fatal(err)
	}
	stdoutW.Close()
	stderrW.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var getContainerWaitMock ContainerWaitFunc = func(ctx context.Context, address string, config *logging.Config, outputSeen func() bool) (<-chan containerd.ExitStatus, error) {
		return make(chan containerd.ExitStatus), nil
	}

	if err := loggingProcessAdapter(ctx, driver, "testDataStore", "", getContainerWaitMock, config, nil, nil); err != nil {
		t.Fatal(err)
	}

	if actual := strings.Join(driver.receivedStdout, ""); actual != expected {
		t.Fatalf("stdout is %q, expected %q", actual, expected)
	}
}

// generateRandomString creates a random string of the given size.
func generateRandomString(size int) string {
	characters := "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	var sb strings.Builder
	for i := 0; i < size; i++ {
		sb.WriteByte(characters[rand.Intn(len(characters))])
	}
	return sb.String()
}

func TestLoggingProcessAdapterTeesRawOutput(t *testing.T) {
	// The broker has to see the container's bytes exactly as they arrive,
	// before they are split into log lines, so that terminal escape sequences
	// and partial lines reach an attached session unchanged.
	stdoutR, stdoutW := io.Pipe()
	stderrR, stderrW := io.Pipe()

	config := &logging.Config{
		ID:        "test-container",
		Namespace: "test-namespace",
		Stdout:    stdoutR,
		Stderr:    stderrR,
	}

	var mu sync.Mutex
	teed := map[string][]byte{}
	tee := func(stream string, p []byte) {
		mu.Lock()
		defer mu.Unlock()
		teed[stream] = append(teed[stream], p...)
	}

	driver := &MockDriver{}
	exitCh := make(chan containerd.ExitStatus, 1)
	wait := func(ctx context.Context, address string, config *logging.Config, outputSeen func() bool) (<-chan containerd.ExitStatus, error) {
		return exitCh, nil
	}

	done := make(chan error, 1)
	go func() {
		done <- loggingProcessAdapter(context.Background(), driver, t.TempDir(), "", wait, config, tee, nil)
	}()

	// A chunk with no trailing newline is exactly the case the log driver
	// buffers but an attached terminal must see immediately.
	_, err := stdoutW.Write([]byte("prompt$ "))
	assert.NilError(t, err)
	_, err = stderrW.Write([]byte("warning\n"))
	assert.NilError(t, err)

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		ok := string(teed["stdout"]) == "prompt$ " && string(teed["stderr"]) == "warning\n"
		mu.Unlock()
		if ok {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	mu.Lock()
	gotOut, gotErr := string(teed["stdout"]), string(teed["stderr"])
	mu.Unlock()
	assert.Equal(t, gotOut, "prompt$ ")
	assert.Equal(t, gotErr, "warning\n")

	stdoutW.Close()
	stderrW.Close()
	exitCh <- *containerd.NewExitStatus(0, time.Now(), nil)

	select {
	case err := <-done:
		assert.NilError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("loggingProcessAdapter did not return")
	}
}

// slowDriver lingers in Process after its channels are closed, the way a
// network-backed log driver does when it is still flushing.
type slowDriver struct {
	MockDriver
	release chan struct{}
}

func (d *slowDriver) Process(stdout <-chan string, stderr <-chan string) error {
	// Drain the way MockDriver does, then linger the way a network-backed
	// driver does while it flushes.
	if err := d.MockDriver.Process(stdout, stderr); err != nil {
		return err
	}
	<-d.release
	return nil
}

func TestLoggingProcessAdapterStopsTheBrokerBeforeTheDriverFinishes(t *testing.T) {
	// The attached sessions must be told the container is gone as soon as its
	// output has been read. Waiting for the log driver first would let a session
	// time out and report a failure for a container that ran fine.
	stdoutR, stdoutW := io.Pipe()
	stderrR, stderrW := io.Pipe()

	config := &logging.Config{
		ID:        "test-container",
		Namespace: "test-namespace",
		Stdout:    stdoutR,
		Stderr:    stderrR,
	}

	driver := &slowDriver{release: make(chan struct{})}
	exitCh := make(chan containerd.ExitStatus, 1)
	wait := func(ctx context.Context, address string, config *logging.Config, outputSeen func() bool) (<-chan containerd.ExitStatus, error) {
		return exitCh, nil
	}

	stopped := make(chan bool, 1)
	done := make(chan error, 1)
	go func() {
		done <- loggingProcessAdapter(context.Background(), driver, t.TempDir(), "", wait, config, nil,
			func(exited bool) { stopped <- exited })
	}()

	stdoutW.Close()
	stderrW.Close()
	exitCh <- *containerd.NewExitStatus(0, time.Now(), nil)

	select {
	case exited := <-stopped:
		// containerd reported a clean exit above, so the sessions may be told.
		assert.Equal(t, exited, true)
	case <-time.After(5 * time.Second):
		t.Fatal("the broker was not stopped while the driver was still running")
	}

	close(driver.release)
	select {
	case err := <-done:
		assert.NilError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("loggingProcessAdapter did not return")
	}
}

func TestLoggingProcessAdapterWithNoneDriverDoesNotStall(t *testing.T) {
	// --log-driver none goes through the logging process now, because that is
	// where the attach broker lives. The none driver discards everything, so it
	// must do so synchronously: queueing for a consumer that never reads would
	// stall the container on its own stdout once the buffer filled.
	stdoutR, stdoutW := io.Pipe()
	stderrR, stderrW := io.Pipe()

	config := &logging.Config{
		ID:        "test-container",
		Namespace: "test-namespace",
		Stdout:    stdoutR,
		Stderr:    stderrR,
	}

	exitCh := make(chan containerd.ExitStatus, 1)
	wait := func(ctx context.Context, address string, config *logging.Config, outputSeen func() bool) (<-chan containerd.ExitStatus, error) {
		return exitCh, nil
	}

	done := make(chan error, 1)
	go func() {
		done <- loggingProcessAdapter(context.Background(), &NoneLogger{}, t.TempDir(), "", wait, config, nil, nil)
	}()

	// Comfortably more lines than the adapter's channels can hold.
	written := make(chan error, 1)
	go func() {
		for range 30000 {
			if _, err := stdoutW.Write([]byte("a line of container output\n")); err != nil {
				written <- err
				return
			}
		}
		written <- nil
	}()

	select {
	case err := <-written:
		assert.NilError(t, err)
	case <-time.After(30 * time.Second):
		t.Fatal("the container blocked writing to a discarding log driver")
	}

	stdoutW.Close()
	stderrW.Close()
	exitCh <- *containerd.NewExitStatus(0, time.Now(), nil)

	select {
	case err := <-done:
		assert.NilError(t, err)
	case <-time.After(10 * time.Second):
		t.Fatal("loggingProcessAdapter did not return")
	}
}

// The CLI reads what it recorded at creation through loguri.LoadCreateSettings,
// which cannot import this package. It has to see what loggerFunc sees in the
// log config, or `start -a` would build a task for a broker the logging process
// never starts, and `start` would not know the container was created with -i.
func TestLoadCreateSettingsReadsTheLogConfig(t *testing.T) {
	const ns, id = "testns", "testid"

	for _, want := range []loguri.CreateSettings{
		{},
		{DisableAttachBroker: true},
		{OpenStdin: true},
		{DisableAttachBroker: true, OpenStdin: true},
	} {
		dataStore := t.TempDir()
		path := LogConfigFilePath(dataStore, ns, id)
		assert.NilError(t, os.MkdirAll(filepath.Dir(path), 0o700))
		b, err := json.Marshal(LogConfig{
			Driver:              "json-file",
			DisableAttachBroker: want.DisableAttachBroker,
			OpenStdin:           want.OpenStdin,
		})
		assert.NilError(t, err)
		assert.NilError(t, os.WriteFile(path, b, 0o600))

		assert.Equal(t, loguri.LoadCreateSettings(dataStore, ns, id), want)
	}

	// A container created by nerdctl < 0.20 has no log config at all.
	assert.Equal(t, loguri.LoadCreateSettings(t.TempDir(), ns, id), loguri.CreateSettings{})
}

// gatedSyncDriver holds its first log entry until released, the way a slow
// synchronous driver keeps the reader that called it busy.
type gatedSyncDriver struct {
	SyncMockDriver
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (d *gatedSyncDriver) WriteLogEntry(stream, line string) error {
	d.once.Do(func() {
		close(d.entered)
		<-d.release
	})
	return d.SyncMockDriver.WriteLogEntry(stream, line)
}

// The exit can be reported while some of the container's output is still in
// the pipe: here a reader is busy handing a chunk to a slow driver. A cancelled
// reader returns ErrCanceled from its next Read whatever is still buffered, so
// cancelling on the exit straight away lost that output, from the log file and
// from every attached session.
func TestLoggingProcessAdapterDrainsOutputAfterTheExit(t *testing.T) {
	stdoutR, stdoutW, err := os.Pipe()
	assert.NilError(t, err)
	defer stdoutR.Close()
	defer stdoutW.Close()
	stderrR, stderrW, err := os.Pipe()
	assert.NilError(t, err)
	defer stderrR.Close()
	defer stderrW.Close()

	config := &logging.Config{
		ID:        "test-container",
		Namespace: "test-namespace",
		Stdout:    stdoutR,
		Stderr:    stderrR,
	}

	driver := &gatedSyncDriver{entered: make(chan struct{}), release: make(chan struct{})}
	exitCh := make(chan containerd.ExitStatus, 1)
	wait := func(ctx context.Context, address string, config *logging.Config, outputSeen func() bool) (<-chan containerd.ExitStatus, error) {
		return exitCh, nil
	}

	done := make(chan error, 1)
	go func() {
		done <- loggingProcessAdapter(context.Background(), driver, t.TempDir(), "", wait, config, nil, nil)
	}()

	// The first chunk keeps the reader in the driver; the second waits in the
	// pipe behind it when the exit arrives. The write ends stay open until
	// then, as the shim keeps them for a non-terminal container.
	_, err = stdoutW.WriteString("first\n")
	assert.NilError(t, err)
	<-driver.entered
	_, err = stdoutW.WriteString("second\n")
	assert.NilError(t, err)
	exitCh <- *containerd.NewExitStatus(0, time.Now(), nil)

	// Long enough for an immediate cancel to have happened.
	time.Sleep(100 * time.Millisecond)
	close(driver.release)
	// On windows cancelreader can interrupt a console read but not a pipe
	// read, so the readers there only end at EOF. The output already in the
	// pipe is still read first, so this does not hide a lost chunk.
	stdoutW.Close()
	stderrW.Close()

	select {
	case err := <-done:
		assert.NilError(t, err)
	case <-time.After(10 * time.Second):
		t.Fatal("loggingProcessAdapter did not return")
	}

	driver.mu.Lock()
	defer driver.mu.Unlock()
	assert.DeepEqual(t, driver.receivedStdout, []string{"first\n", "second\n"})
}
