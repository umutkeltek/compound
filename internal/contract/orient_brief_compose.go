package contract

import (
	"io"
	"time"

	"compound/internal/envelope"
	"compound/internal/mem"
)

type OrientBriefBuild func() (envelope.ContextPack, *mem.CurrentView, error)

func ComposeOrientBrief(homePath string, in Input, args, facets []string, now time.Time, stderr io.Writer, build OrientBriefBuild) (string, error) {
	meaning := StartOrientBriefMeaning(homePath, in)
	picker := StartOrientBriefPicker(homePath, in)
	built := make(chan struct{})
	prepared := make(chan preparedBriefRecall, 1)
	go func() {
		defer close(prepared)
		if meaning != nil && meaning.Pending != nil {
			select {
			case <-meaning.Pending.done:
			case <-built:
				return
			}
		}
		if picker != nil {
			select {
			case <-picker.done:
			case <-built:
				return
			}
		}
		prepared <- prepareBriefRecall(homePath, in, now, meaning, picker, facets)
	}()
	pack, view, err := build()
	close(built)
	sources, ok := <-prepared
	if err != nil {
		return "", err
	}
	briefIn := OrientBriefInput{HomePath: homePath, Input: in, Pack: pack, FullCommand: OrientFullPackCommand(args), Now: now, MemoryView: view, Meaning: meaning, Picker: picker, Facets: facets}
	if ok && !sources.recall.KnowledgeTimedOut {
		recall := sources.withMemory(homePath, pack, view)
		briefIn.Recall = &recall
	}
	brief, served := RenderOrientBriefServed(briefIn)
	RecordBriefServed(briefIn, served, brief, stderr)
	return brief, nil
}

func ComposeTransientOrientBrief(homePath string, in Input, pol OrientationPolicy, now time.Time) (string, error) {
	in.ReadOnlyRetrieval = true
	args := []string{"--harness", in.Harness, "--cwd", in.Cwd, "--task", in.Task, "--brief"}
	return ComposeOrientBrief(homePath, in, args, nil, now, io.Discard, func() (envelope.ContextPack, *mem.CurrentView, error) {
		runtime, err := MaterializeRuntime(in, pol, homePath, now)
		if err == nil {
			runtime, err = SealRuntimeMaterialization(runtime)
		}
		return runtime.ContextPack, runtime.MemoryView, err
	})
}
