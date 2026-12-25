package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"bbflow/internal/client"
	"bbflow/internal/history"
)

const artifactUsage = `Usage:
  bbflow [--dir DIR] artifact create FILE.html|DIR
  bbflow [--dir DIR] artifact update ID FILE.html|DIR`

func artifactCommand(target client.Target, args []string) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		fmt.Println(artifactUsage)
		return nil
	}
	command := args[0]
	if command != "create" && command != "update" {
		return fmt.Errorf("unknown artifact command %q\n%s", command, artifactUsage)
	}
	flags := flag.NewFlagSet("artifact "+command, flag.ContinueOnError)
	flags.Usage = func() { fmt.Fprintln(flags.Output(), artifactUsage) }
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if command == "create" && flags.NArg() != 1 || command == "update" && flags.NArg() != 2 {
		return errors.New(artifactUsage)
	}
	session := os.Getenv("BBFLOW_SESSION")
	if session == "" {
		return errors.New("run this command in a bbflow session or set BBFLOW_SESSION to its ID")
	}
	var id history.ArtifactID
	if command == "update" {
		id = history.ArtifactID(flags.Arg(0))
		if id == "" {
			return errors.New("an update needs an artifact ID")
		}
	}
	path := flags.Arg(flags.NArg() - 1)
	if path == "" {
		return errors.New("choose an HTML file or a folder")
	}
	path = filepath.Clean(path)
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	dir := path
	if info.Mode()&os.ModeSymlink != 0 {
		return errors.New("an artifact cannot be a symbolic link")
	}
	if !info.IsDir() {
		dir = filepath.Dir(path)
		switch strings.ToLower(filepath.Ext(path)) {
		case ".htm", ".html":
		default:
			return errors.New("choose an .html or .htm file or a folder with index.html")
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	var files []history.ArtifactFile
	data := &artifactReader{root: root}
	defer data.close()
	add := func(name, stored string, stat fs.FileInfo) error {
		if !stat.Mode().IsRegular() {
			return fmt.Errorf("expected a regular file: %s", name)
		}
		if stat.Size() > history.MaxArtifactFileBytes {
			return fmt.Errorf("artifact file %q exceeds 64 MiB", name)
		}
		if len(files) >= history.MaxArtifactFiles {
			return errors.New("an artifact cannot exceed 1,000 files")
		}
		files = append(files, history.ArtifactFile{Path: stored, Size: uint32(stat.Size())})
		data.pending = append(data.pending, artifactSource{name, stat})
		return nil
	}
	if info.IsDir() {
		actual, err := root.Stat(".")
		if err != nil || !os.SameFile(info, actual) {
			return errors.New("artifact folder changed before upload")
		}
		err = fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
			if err != nil || name == "." {
				return err
			}
			if !history.ValidArtifactPath(name) {
				return fmt.Errorf("hidden or invalid artifact path %q", name)
			}
			if entry.IsDir() {
				return nil
			}
			stat, err := entry.Info()
			if err != nil {
				return err
			}
			return add(name, name, stat)
		})
		if err != nil {
			return err
		}
	} else if err := add(filepath.Base(path), "index.html", info); err != nil {
		return err
	}
	link, err := target.UploadArtifact(history.SessionID(session), id, files, data)
	if err != nil {
		return err
	}
	fmt.Println(link)
	return nil
}

type artifactSource struct {
	name string
	info fs.FileInfo
}

// Open one file at a time under the selected root. A replacement or a size
// change must not shift the boundary between two files in the upload.
type artifactReader struct {
	root    *os.Root
	pending []artifactSource
	file    *os.File
	read    int64
}

func (r *artifactReader) close() {
	if r.file != nil {
		r.file.Close()
		r.file = nil
	}
}

func (r *artifactReader) Read(p []byte) (int, error) {
	for len(r.pending) > 0 {
		next := r.pending[0]
		if r.file == nil {
			file, err := r.root.OpenFile(next.name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
			if err != nil {
				return 0, err
			}
			r.file = file
			info, err := file.Stat()
			if err != nil || !os.SameFile(info, next.info) || info.Size() != next.info.Size() {
				return 0, fmt.Errorf("file changed before upload: %s", next.name)
			}
			r.read = 0
		}
		n, err := r.file.Read(p)
		r.read += int64(n)
		if r.read > next.info.Size() || err == io.EOF && r.read != next.info.Size() {
			return 0, fmt.Errorf("file changed during upload: %s", next.name)
		}
		if err != io.EOF {
			return n, err
		}
		r.close()
		r.pending = r.pending[1:]
	}
	return 0, io.EOF
}
