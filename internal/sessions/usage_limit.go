package sessions

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"ccdr/internal/platform"
)

type UsageLimit struct {
	UUID     string
	ResetsAt int64
}

type TranscriptUsageLimit struct {
	UsageLimit
	Timestamp time.Time
}

type RateLimitInfo struct {
	Status      string   `json:"status"`
	Type        string   `json:"rateLimitType"`
	Utilization *float64 `json:"utilization"`
	ResetsAt    int64    `json:"resetsAt"`
}

func (i RateLimitInfo) RejectsFiveHour() bool {
	return i.Status == "rejected" && i.Type == "five_hour" && i.ResetsAt > 0 && i.ResetsAt <= 8_640_000_000_000
}

// LatestUsageLimit reads backwards to the last main conversation row. Large
// transcripts usually need only one block, even when metadata follows the turn.
func (s *Store) LatestUsageLimit(ctx context.Context, row Session) (TranscriptUsageLimit, error) {
	path, ok := s.TranscriptPath(row)
	if !ok {
		return TranscriptUsageLimit{}, os.ErrNotExist
	}
	file, err := os.OpenFile(path, os.O_RDONLY|platform.OpenNoFollowFlags, 0)
	if err != nil {
		return TranscriptUsageLimit{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return TranscriptUsageLimit{}, err
	}
	if !info.Mode().IsRegular() {
		return TranscriptUsageLimit{}, errors.New("transcript is not a regular file")
	}
	size := info.Size()
	if size == 0 {
		return TranscriptUsageLimit{}, nil
	}
	var buf [64 << 10]byte
	end := size - 1 // The final newline terminates the first row to inspect.
	for pos := size; pos > 0; {
		if err := ctx.Err(); err != nil {
			return TranscriptUsageLimit{}, err
		}
		offset := max(0, pos-int64(len(buf)))
		block := buf[:pos-offset]
		if _, err := file.ReadAt(block, offset); err != nil {
			return TranscriptUsageLimit{}, err
		}
		if pos == size {
			if block[len(block)-1] != '\n' {
				return TranscriptUsageLimit{}, errors.New("transcript has an incomplete last row")
			}
			block = block[:len(block)-1]
		}
		for {
			i := bytes.LastIndexByte(block, '\n')
			if i < 0 && offset != 0 {
				break
			}
			start := offset + int64(i+1)
			length := end - start
			if length > transcriptVisitLineLimit {
				return TranscriptUsageLimit{}, errors.New("transcript line exceeds scan limit")
			}
			line := block[i+1:]
			if int64(len(line)) != length {
				line = make([]byte, length)
				if _, err := file.ReadAt(line, start); err != nil {
					return TranscriptUsageLimit{}, err
				}
			}
			if limit, conversational := usageLimitRow(line, start); conversational {
				return limit, nil
			}
			if i < 0 {
				break
			}
			end, block = start-1, block[:i]
		}
		pos = offset
	}
	return TranscriptUsageLimit{}, nil
}

func usageLimitRow(line []byte, offset int64) (TranscriptUsageLimit, bool) {
	var row struct {
		Type, UUID, Error string
		Timestamp         string
		IsSidechain       bool
		QuotaLimits       RateLimitInfo
		APIErrorParams    struct {
			RateLimit *RateLimitInfo `json:"rate_limit_info"`
		} `json:"api_error_params"`
	}
	if err := json.Unmarshal(line, &row); err != nil && row.Type == "" {
		return TranscriptUsageLimit{}, false
	}
	if row.IsSidechain || (row.Type != "assistant" && row.Type != "user") {
		return TranscriptUsageLimit{}, false
	}
	if row.Type != "assistant" {
		return TranscriptUsageLimit{}, true
	}
	quota := row.QuotaLimits
	if row.APIErrorParams.RateLimit != nil {
		quota = *row.APIErrorParams.RateLimit
	} else if row.Error != "rate_limit" {
		return TranscriptUsageLimit{}, true
	}
	if !quota.RejectsFiveHour() {
		return TranscriptUsageLimit{}, true
	}
	if row.UUID == "" {
		row.UUID = fmt.Sprintf("line:%d:%x", offset, sha256.Sum256(line))
	}
	at, _ := time.Parse(time.RFC3339Nano, row.Timestamp)
	return TranscriptUsageLimit{
		UsageLimit: UsageLimit{UUID: row.UUID, ResetsAt: quota.ResetsAt},
		Timestamp:  at,
	}, true
}
