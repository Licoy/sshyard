package sftpsvc

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestArchiveProgress(t *testing.T) {
	for _, format := range []ArchiveFormat{Zip, TarGz} {
		t.Run(format.Ext(), func(t *testing.T) {
			dir := t.TempDir()
			const size = 2 << 20
			mustWrite(t, filepath.Join(dir, "d", "big"), strings.Repeat("x", size))
			mustWrite(t, filepath.Join(dir, "d", "empty"), "")
			dst := filepath.Join(dir, "out"+format.Ext())
			compress := func(ctx context.Context, report func(ArchiveProgress)) error {
				return CompressLocalWithProgress(ctx, dir, []string{"d"}, dst, format, report)
			}
			extract := func(ctx context.Context, report func(ArchiveProgress)) error {
				return ExtractLocalWithProgress(ctx, dst, t.TempDir(), report)
			}
			for _, op := range []struct {
				name string
				run  func(context.Context, func(ArchiveProgress)) error
			}{{"compress", compress}, {"extract", extract}} {
				t.Run(op.name, func(t *testing.T) {
					ctx, cancel := context.WithCancel(context.Background())
					defer cancel()
					err := op.run(ctx, func(p ArchiveProgress) {
						if p.Bytes > 0 && p.Bytes < size {
							if p.Files != 0 || filepath.ToSlash(p.Name) != "d/big" {
								t.Errorf("incomplete first file: %+v", p)
							}
							cancel()
						}
					})
					if !errors.Is(err, context.Canceled) {
						t.Fatalf("cancel during first file: %v", err)
					}
					if op.name == "compress" {
						if _, err := os.Stat(dst); !errors.Is(err, os.ErrNotExist) {
							t.Fatalf("canceled archive not removed: %v", err)
						}
					}
					var last ArchiveProgress
					start := time.Now()
					updates := 0
					err = op.run(context.Background(), func(p ArchiveProgress) {
						if p.Bytes < last.Bytes || p.Files < last.Files {
							t.Errorf("progress regressed from %+v to %+v", last, p)
						}
						if p.Bytes > 0 && p.Bytes < size {
							updates++
						}
						last = p
					})
					if err != nil {
						t.Fatal(err)
					}
					if last.Files != 2 || last.Bytes != size {
						t.Errorf("final progress: %+v", last)
					}
					if updates < 1 || updates > 1+int(time.Since(start)/(200*time.Millisecond)) {
						t.Errorf("unexpected number of intermediate updates for one file: %d", updates)
					}
				})
			}
		})
	}
}
