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

package jsonfile

import (
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/containerd/log"

	"github.com/containerd/nerdctl/v2/pkg/timestamp"
)

// Entry is compatible with Docker "json-file" logs
type Entry struct {
	Log    string    `json:"log,omitempty"`    // line, including "\r\n"
	Stream string    `json:"stream,omitempty"` // "stdout" or "stderr"
	Time   time.Time `json:"time"`             // e.g. "2020-12-11T20:29:41.939902251Z"
}

func Path(dataStore, ns, id string) string {
	// the file name corresponds to Docker
	return filepath.Join(dataStore, "containers", ns, id, id+"-json.log")
}

// SyncEncoder writes individual json-file log entries to a writer. Its Encode
// method is safe for concurrent use, so it can be shared between the goroutines
// reading a container's stdout and stderr.
type SyncEncoder struct {
	mu          sync.Mutex
	enc         *json.Encoder
	writer      io.Writer
	writeFailed bool
}

// NewSyncEncoder returns a SyncEncoder that writes to w.
func NewSyncEncoder(w io.Writer) *SyncEncoder {
	return &SyncEncoder{enc: json.NewEncoder(w), writer: w}
}

// Encode writes a single log entry for the given stream.
func (s *SyncEncoder) Encode(stream, line string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.writeFailed {
		// End any partial record before resuming. Encoder retains write errors,
		// so it must also be recreated when the underlying writer recovers.
		if _, err := io.WriteString(s.writer, "\n"); err != nil {
			return err
		}
		s.enc = json.NewEncoder(s.writer)
		s.writeFailed = false
	}
	err := s.enc.Encode(&Entry{Stream: stream, Log: line, Time: time.Now().UTC()})
	s.writeFailed = err != nil
	return err
}

func Encode(stdout <-chan string, stderr <-chan string, writer io.Writer) error {
	enc := NewSyncEncoder(writer)
	var wg sync.WaitGroup
	wg.Add(2)
	f := func(dataChan <-chan string, name string) {
		defer wg.Done()
		for logEntry := range dataChan {
			if err := enc.Encode(name, logEntry); err != nil {
				// A stopped consumer backs up container stdout/stderr indefinitely.
				// Drop unwritable records but keep draining and retry future writes.
				log.L.WithError(err).Error("failed to encode JSON log entry")
			}
		}
	}
	go f(stdout, "stdout")
	go f(stderr, "stderr")
	wg.Wait()
	return nil
}

func writeEntry(e *Entry, stdout, stderr io.Writer, refTime time.Time, timestamps bool, since string, until string) error {
	output := []byte{}

	if since != "" {
		ts, err := timestamp.GetTimestamp(since, refTime)
		if err != nil {
			return fmt.Errorf("invalid value for \"since\": %w", err)
		}
		v := strings.Split(ts, ".")
		i, err := strconv.ParseInt(v[0], 10, 64)
		if err != nil {
			return err
		}
		if e.Time.Before(time.Unix(i, 0)) {
			return nil
		}
	}

	if until != "" {
		ts, err := timestamp.GetTimestamp(until, refTime)
		if err != nil {
			return fmt.Errorf("invalid value for \"until\": %w", err)
		}
		v := strings.Split(ts, ".")
		i, err := strconv.ParseInt(v[0], 10, 64)
		if err != nil {
			return err
		}
		if e.Time.After(time.Unix(i, 0)) {
			return nil
		}
	}

	if timestamps {
		output = append(output, []byte(e.Time.Format(time.RFC3339Nano))...)
		output = append(output, ' ')
	}

	output = append(output, []byte(e.Log)...)

	var writeTo io.Writer
	switch e.Stream {
	case "stdout":
		writeTo = stdout
	case "stderr":
		writeTo = stderr
	default:
		log.L.Errorf("unknown stream name %q, entry=%+v", e.Stream, e)
	}

	if writeTo != nil {
		_, err := writeTo.Write(output)
		return err
	}
	return nil
}

func Decode(stdout, stderr io.Writer, r io.Reader, timestamps bool, since string, until string) ([]byte, error) {
	dec := json.NewDecoder(r)
	now := time.Now()
	for {
		var e Entry
		if err := dec.Decode(&e); err == io.EOF {
			break
		} else if err != nil {
			line, readErr := io.ReadAll(dec.Buffered())
			if readErr != nil {
				return nil, readErr
			}
			return line, err
		}

		// Write out the entry directly
		err := writeEntry(&e, stdout, stderr, now, timestamps, since, until)
		if err != nil {
			log.L.WithError(err).Errorf("error while writing log entry to output stream")
		}
	}

	return nil, nil
}
