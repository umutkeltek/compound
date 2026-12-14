package doctor

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
)

type ProbeHomes struct {
	init     func(string) error
	once     sync.Once
	scratch  string
	template string
	err      error
}

func NewProbeHomes(init func(string) error) *ProbeHomes {
	return &ProbeHomes{init: init}
}

func (p *ProbeHomes) Make(homePath string) error {
	p.once.Do(func() {
		p.scratch, p.err = os.MkdirTemp("", "compound-hook-probe-template-")
		if p.err == nil {
			p.template = filepath.Join(p.scratch, "home")
			p.err = p.init(p.template)
		}
	})
	if p.err == nil {
		created, err := copyProbeHome(p.template, homePath)
		if err == nil {
			return nil
		}
		if created {
			if err := os.RemoveAll(homePath); err != nil {
				return err
			}
		}
	}
	return p.init(homePath)
}

func (p *ProbeHomes) Close() error {
	if p.scratch == "" {
		return nil
	}
	return os.RemoveAll(p.scratch)
}

func copyProbeHome(src, dst string) (bool, error) {
	created := false
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		mode := info.Mode() & (fs.ModePerm | fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky)
		switch {
		case info.IsDir():
			if err := os.Mkdir(target, mode.Perm()); err != nil {
				return err
			}
			created = true
		case info.Mode().IsRegular():
			if err := copyProbeHomeFile(path, target, mode.Perm()); err != nil {
				return err
			}
		default:
			return fmt.Errorf("probe home template holds a non-regular entry: %s", rel)
		}
		return os.Chmod(target, mode)
	})
	return created, err
}

func copyProbeHomeFile(src, dst string, perm fs.FileMode) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	_, werr := f.Write(data)
	return errors.Join(werr, f.Close())
}
