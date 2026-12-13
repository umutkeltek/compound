package proofscope

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
)

type GoTestOutput struct {
	Out     io.Writer
	pending []byte
	passed  bool
}

func (g *GoTestOutput) Write(data []byte) (int, error) {
	n := len(data)
	for len(data) > 0 {
		i := bytes.IndexByte(data, '\n')
		if i < 0 {
			g.pending = append(g.pending, data...)
			break
		}
		line := append(g.pending, data[:i+1]...)
		data, g.pending = data[i+1:], line[:0]
		var event struct{ Action, Package, Test, Output string }
		if json.Unmarshal(line, &event) == nil && event.Action != "" {
			if event.Action == "pass" && event.Test != "" && event.Package != "" {
				g.passed = true
			}
			if event.Output == "" {
				continue
			}
			line = []byte(event.Output)
		}
		if _, err := g.Out.Write(line); err != nil {
			return 0, err
		}
	}
	return n, nil
}

func (g *GoTestOutput) Finish() error {
	if len(g.pending) > 0 {
		if _, err := g.Out.Write(g.pending); err != nil {
			return err
		}
	}
	if !g.passed {
		return errors.New("no tests passed: Go test gate was empty or skipped every test")
	}
	return nil
}
