package logreader

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
)

// ErrPageTooLarge directs callers with oversized legacy lines to the bounded
// byte cursor API, which can return long lines in lossless fragments.
var ErrPageTooLarge = errors.New("log page exceeds 64 KiB; use byte cursor pagination")

func (e *entry) index(ctx context.Context, file *os.File, size int64) error {
	if e.indexed >= size {
		return nil
	}
	buffer := make([]byte, MaxPageBytes)
	for e.indexed < size {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := file.ReadAt(buffer[:min(int64(len(buffer)), size-e.indexed)], e.indexed)
		if err != nil && err != io.EOF {
			return err
		}
		if n == 0 {
			return io.ErrUnexpectedEOF
		}
		for _, b := range buffer[:n] {
			e.indexed++
			if b == '\n' {
				contentBytes := e.pendingBytes
				if e.previous == '\r' && contentBytes > 0 {
					contentBytes--
				}
				if contentBytes > 0 {
					e.complete++
					if e.complete%e.stride == 0 {
						e.checkpoints = append(e.checkpoints, checkpoint{e.complete, e.indexed})
						if len(e.checkpoints) > 4096 {
							e.stride *= 2
							compact := e.checkpoints[:0]
							for _, point := range e.checkpoints {
								if point.line%e.stride == 0 {
									compact = append(compact, point)
								}
							}
							e.checkpoints = compact
						}
					}
				}
				e.pendingBytes = 0
			} else {
				e.pendingBytes++
			}
			e.previous = b
		}
	}
	return nil
}

// ReadSlice preserves legacy filtered line offsets and exact totals. The first
// access indexes the file with a fixed buffer; later reads index only appends
// and seek to a sparse checkpoint, rather than rescanning the whole history.
// For constant-I/O reads (including first access), use ReadCursor.
func (r *Reader) ReadSlice(ctx context.Context, path string, count int, tail bool, offset int) (Slice, error) {
	result := Slice{Lines: []string{}}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	// Serialize open/stat with generation refresh, just like cursor reads.
	e := r.cached(path)
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return result, err
	}
	file, err := os.Open(path)
	if os.IsNotExist(err) {
		return result, nil
	}
	if err != nil {
		return result, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return result, err
	}
	if err := e.refresh(file, info); err != nil {
		return result, err
	}
	if err := e.index(ctx, file, info.Size()); err != nil {
		return result, err
	}
	result.Total = e.complete
	if e.pendingBytes > 0 {
		result.Total++
	}
	count = max(0, min(count, MaxPageLines))
	offset = max(0, min(offset, result.Total))
	if tail {
		count = max(1, count)
		offset = max(0, result.Total-count)
	}
	if count == 0 || offset == result.Total {
		return result, nil
	}
	checkpointIndex := sort.Search(len(e.checkpoints), func(i int) bool { return e.checkpoints[i].line > offset }) - 1
	point := e.checkpoints[max(0, checkpointIndex)]
	if _, err := file.Seek(point.offset, io.SeekStart); err != nil {
		return result, err
	}
	reader := bufio.NewReader(io.LimitReader(file, info.Size()-point.offset))
	current := point.line
	var line strings.Builder
	var lineBytes int64
	var previous byte
	pageBytes := 0
	for len(result.Lines) < count {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		fragment, readErr := reader.ReadSlice('\n')
		done := readErr != bufio.ErrBufferFull
		content := fragment
		newline := len(content) > 0 && content[len(content)-1] == '\n'
		if newline {
			content = content[:len(content)-1]
		}
		lineBytes += int64(len(content))
		if current >= offset {
			if pageBytes+line.Len()+len(content) > MaxPageBytes {
				return result, ErrPageTooLarge
			}
			line.Write(content)
		}
		if len(content) > 0 {
			previous = content[len(content)-1]
		}
		if done {
			length := lineBytes
			if newline && previous == '\r' && length > 0 {
				length--
			}
			if length > 0 {
				if current >= offset {
					text := line.String()
					if newline {
						text = strings.TrimSuffix(text, "\r")
					}
					result.Lines = append(result.Lines, text)
					pageBytes += len(text)
				}
				current++
			}
			line.Reset()
			lineBytes = 0
			previous = 0
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil && readErr != bufio.ErrBufferFull {
			return result, fmt.Errorf("read log: %w", readErr)
		}
	}
	return result, nil
}
