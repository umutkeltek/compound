package work

import (
	"context"
	"sync"
	"time"

	"compound/internal/envelope"
)

const workbenchDeliveryRepositories = 8

type workbenchGitDelivery struct {
	item      WorkbenchItem
	integrity []string
}

func (s *Store) workbenchGitDeliveries(ctx context.Context, works []envelope.WorkEnvelope, now time.Time) []*workbenchGitDelivery {
	deliveries := make([]*workbenchGitDelivery, len(works))
	byRepository := map[string][]int{}
	var repositories []string
	for position, w := range works {
		if w.GitDelivery == nil || envelope.IsTerminalWorkState(w.State) {
			continue
		}
		root := w.GitDelivery.TargetWorktreeRoot
		if _, known := byRepository[root]; !known {
			repositories = append(repositories, root)
		}
		byRepository[root] = append(byRepository[root], position)
	}
	slots := make(chan struct{}, workbenchDeliveryRepositories)
	var group sync.WaitGroup
	for _, root := range repositories {
		positions := byRepository[root]
		slots <- struct{}{}
		group.Go(func() {
			defer func() { <-slots }()
			facts := newLandingGitFacts()
			for _, position := range positions {
				if ctx != nil && ctx.Err() != nil {
					return
				}
				var report WorkbenchReport
				item := workbenchEnvelopeItem(works[position])
				s.applyWorkbenchGitDeliveryWithFacts(&item, works[position], &report, now, facts)
				deliveries[position] = &workbenchGitDelivery{item: item, integrity: report.Integrity}
			}
		})
	}
	group.Wait()
	return deliveries
}
