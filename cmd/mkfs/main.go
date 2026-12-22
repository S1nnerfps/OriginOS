package main

import (
	"flag"
	"fmt"
	"originos/internal/diskfs"
	"originos/internal/fsimage"
	"os"
	"strings"
)

type imports []fsimage.Entry

func (v *imports) String() string { return "image-path=host-file" }
func (v *imports) Set(value string) error {
	target, source, ok := strings.Cut(value, "=")
	if !ok || source == "" {
		return fmt.Errorf("use /image/path=host-file")
	}
	*v = append(*v, fsimage.Entry{Path: target, Source: source})
	return nil
}

func main() {
	var files imports
	flag.Var(&files, "add", "import /image/path=host-file (repeatable; creates parent directories)")
	image := flag.String("image", "", "new image path (existing files are refused)")
	blocks := flag.Uint64("blocks", 8192, "4096-byte block count")
	inodes := flag.Uint64("inodes", 128, "inode count, including reserved inode zero")
	journal := flag.Uint64("journal", 33, "reserved journal blocks (2..257)")
	inspect := flag.Bool("check", false, "verify existing image (empty, or supplied -add file contents)")
	flag.Parse()
	if *image == "" || flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "use -image PATH [-check]")
		os.Exit(2)
	}
	if len(files) > 0 {
		var manifest []fsimage.ManifestEntry
		var err error
		if *inspect {
			manifest, err = fsimage.Verify(*image, files)
		} else {
			if *blocks > 0xffffffff || *inodes > 0xffffffff || *journal > 0xffffffff {
				fmt.Fprintln(os.Stderr, "geometry exceeds uint32")
				os.Exit(2)
			}
			s, status := diskfs.Layout(uint32(*blocks), uint32(*inodes), uint32(*journal))
			if status != diskfs.OK {
				fmt.Fprintln(os.Stderr, "invalid geometry", status)
				os.Exit(2)
			}
			manifest, err = fsimage.Build(*image, s, files)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		for _, entry := range manifest {
			fmt.Printf("%s %d bytes sha256=%s\n", entry.Path, entry.Size, entry.SHA256)
		}
		fmt.Printf("OriginFS populated image verified: %d files\n", len(manifest))
		return
	}
	if !*inspect {
		if *blocks > 0xffffffff || *inodes > 0xffffffff || *journal > 0xffffffff {
			fmt.Fprintln(os.Stderr, "geometry exceeds uint32")
			os.Exit(2)
		}
		s, e := diskfs.Layout(uint32(*blocks), uint32(*inodes), uint32(*journal))
		if e != diskfs.OK {
			fmt.Fprintln(os.Stderr, "invalid geometry:", e)
			os.Exit(2)
		}
		if err := diskfs.CreateEmpty(*image, s); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	f, err := os.Open(*image)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	s, err := diskfs.VerifyEmpty(f, info.Size())
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("OriginFS v1 verified: %d blocks, %d inodes, data starts at %d\n", s.Blocks, s.Inodes, s.DataStart)
}
