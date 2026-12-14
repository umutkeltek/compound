//go:build !darwin

package eventstore

func bulkSegmentStats(string) map[string]sealedStat { return nil }
