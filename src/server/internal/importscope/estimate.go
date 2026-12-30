package importscope

import (
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The rates of the time estimate. Every one is a wide range, because every one comes from the
// records of a single repository, read on 2026-12-20, and from one measurement of the capture
// program on the same day. They are a rule of thumb, not a measurement. Revise them when more
// repositories have been imported. Only elapsed time is estimated, never tokens or a share of
// any usage allowance.
const (
	// Discovery took about 2 minutes for each 1,000 source files.
	discoveryMinutesPer1000FilesLow  = 1.0
	discoveryMinutesPer1000FilesHigh = 3.0
	discoveryMinutesFloorLow         = 1
	discoveryMinutesFloorHigh        = 2

	// The repository guide took about 60 to 100 minutes, whatever the size.
	guideMinutesLow  = 60
	guideMinutesHigh = 100

	// The workspace has no record yet. These are a guess to replace with the first measurement.
	workspaceMinutesLow  = 5
	workspaceMinutesHigh = 20

	// Tests took about 3 minutes of machine time for each 100 test cases.
	testMinutesPer100Low  = 2.0
	testMinutesPer100High = 5.0

	// The capture program took 1 to 2 minutes for each screen, and the agent needs more time for
	// page scripts and fixes. Measured on 2026-12-20.
	screenMinutesLow  = 3
	screenMinutesHigh = 8
)

// Complexity labels the high end of a range on a scale from 1 to 5.
func Complexity(highMinutes uint32) web.ImportComplexity {
	switch {
	case highMinutes <= 10:
		return web.ImportComplexity_IMPORT_COMPLEXITY_TRIVIAL
	case highMinutes <= 30:
		return web.ImportComplexity_IMPORT_COMPLEXITY_SMALL
	case highMinutes <= 90:
		return web.ImportComplexity_IMPORT_COMPLEXITY_MODERATE
	case highMinutes <= 240:
		return web.ImportComplexity_IMPORT_COMPLEXITY_LARGE
	}
	return web.ImportComplexity_IMPORT_COMPLEXITY_VERY_LARGE
}

func ceil(v float64) uint32 {
	n := uint32(v)
	if float64(n) < v {
		n++
	}
	return n
}

func entry(part web.ImportPart, component string, count, low, high uint32) *web.ImportPartEstimate {
	// The upper bound is always above the lower bound.
	high = max(high, low+1)
	return &web.ImportPartEstimate{Part: part, Component: component, Count: count, MinutesLow: low, MinutesHigh: high, Complexity: Complexity(high)}
}

// Estimate returns the time of each part of the import from the counts of a scan. Tests and the
// user interface have one entry for each component that has any, and none when none is found.
func Estimate(inv *web.RepositoryInventory) []*web.ImportPartEstimate {
	files := inv.GetFiles()
	out := []*web.ImportPartEstimate{
		entry(web.ImportPart_IMPORT_PART_DISCOVERY, "", files,
			max(discoveryMinutesFloorLow, ceil(discoveryMinutesPer1000FilesLow*float64(files)/1000)),
			max(discoveryMinutesFloorHigh, ceil(discoveryMinutesPer1000FilesHigh*float64(files)/1000))),
		entry(web.ImportPart_IMPORT_PART_GUIDE, "", 0, guideMinutesLow, guideMinutesHigh),
		entry(web.ImportPart_IMPORT_PART_WORKSPACE, "", 0, workspaceMinutesLow, workspaceMinutesHigh),
	}
	// A component whose test files were not all read has no estimate for tests, which differs from a measured zero.
	// The same holds for its screens, and neither part depends on the other.
	for _, c := range inv.GetComponents() {
		if n := c.GetTests(); n > 0 && !c.GetTestsPartial() {
			out = append(out, entry(web.ImportPart_IMPORT_PART_TESTS, c.GetName(), n,
				max(1, ceil(testMinutesPer100Low*float64(n)/100)), max(1, ceil(testMinutesPer100High*float64(n)/100))))
		}
	}
	for _, c := range inv.GetComponents() {
		if n := c.GetScreens(); n > 0 && !c.GetScreensPartial() {
			out = append(out, entry(web.ImportPart_IMPORT_PART_INTERFACE, c.GetName(), n, n*screenMinutesLow, n*screenMinutesHigh))
		}
	}
	return out
}
