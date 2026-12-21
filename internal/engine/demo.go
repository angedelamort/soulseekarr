package engine

import (
	"context"
	"io"
	"strings"
	"time"
)

type Demo struct {
	Ctx   context.Context
	Hooks Hooks
}

func (d Demo) Status() Status                   { return Status{State: "demo", Username: "adlm_test"} }
func (d Demo) Publish(uint32, uint32)           {}
func (d Demo) SendChat(string, string) error    { return nil }
func (d Demo) SetTransferPolicy(TransferPolicy) {}
func demoFiles(peer string) []File {
	album, ext := "Night Atlas", "flac"
	if peer == "archivist" {
		ext = "mp3"
	}
	if peer == "radiowave" {
		album = "Night Atlas (Deluxe)"
	}
	sample, depth, bitrate, duration := uint32(44100), uint32(16), uint32(320), uint32(213)
	names := []string{"First Light", "Meridian", "Tidal Lock", "Sundown", "Night Atlas", "Low Orbit", "Daybreak", "Far Horizon"}
	files := make([]File, 0, len(names))
	for i, name := range names {
		f := File{Path: "Music\\Juniper Static\\" + album + "\\0" + string(rune('1'+i)) + ". " + name + "." + ext, Size: int64(262144 + i*32768), Duration: &duration}
		if ext == "mp3" {
			f.Bitrate = &bitrate
		} else {
			f.SampleRate, f.BitDepth = &sample, &depth
		}
		files = append(files, f)
	}
	return files
}
func (d Demo) Search(t uint32, q string) error {
	return d.search(t, "", q)
}
func (d Demo) UserSearch(t uint32, user, q string) error {
	return d.search(t, user, q)
}
func (d Demo) search(t uint32, user, q string) error {
	go func() {
		for i, p := range []string{"needlecraft", "archivist", "radiowave"} {
			if user != "" && !strings.EqualFold(p, user) {
				continue
			}
			select {
			case <-d.Ctx.Done():
				return
			case <-time.After(time.Duration(140+70*i) * time.Millisecond):
			}
			files := demoFiles(p)
			matches := files[:0]
			for _, f := range files {
				if match(strings.ToLower(f.Path), strings.Fields(strings.ToLower(q)), nil) {
					matches = append(matches, f)
				}
			}
			if len(matches) > 0 {
				d.Hooks.Result(Reply{p, t, matches, i != 1, uint32(2540000 - i*490000), uint32(i)})
			}
		}
	}()
	return nil
}
func (d Demo) Browse(ctx context.Context, user string) ([]File, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(160 * time.Millisecond):
		return demoFiles(user), nil
	}
}
func (d Demo) BrowseFolder(ctx context.Context, user, folder string) ([]File, error) {
	folder = strings.ReplaceAll(strings.TrimSpace(folder), "/", "\\")
	if folder == "" {
		return nil, ErrBrowseUnreadable
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(120 * time.Millisecond):
	}
	prefix := folder + "\\"
	out := make([]File, 0)
	for _, file := range demoFiles(user) {
		dir := file.Path
		if i := strings.LastIndexByte(dir, '\\'); i >= 0 {
			dir = dir[:i]
		}
		if dir == folder || strings.HasPrefix(dir, prefix) {
			out = append(out, file)
		}
	}
	return out, nil
}
func (d Demo) Download(ctx context.Context, user string, f File, offset int64, w io.Writer, state func(string)) error {
	state("remote_queued")
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(150 * time.Millisecond):
	}
	state("transferring")
	b := make([]byte, 32768)
	for p := offset; p < f.Size; {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
		n, err := w.Write(b[:min(int64(len(b)), f.Size-p)])
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		p += int64(n)
	}
	return nil
}
