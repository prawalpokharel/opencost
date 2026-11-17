package opencost

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/opencost/opencost/core/pkg/util"
)

func TestAllocation_UsageCoverage(t *testing.T) {
	var nilAlloc *Allocation
	if nilAlloc.CPUUsageCoverage() != 0.0 || nilAlloc.RAMUsageCoverage() != 0.0 {
		t.Errorf("nil Allocation: expected coverage 0")
	}

	cases := map[string]struct {
		observed float64
		total    float64
		expected float64
	}{
		"no hours":            {0, 0, 0},
		"nothing observed":    {0, 4, 0},
		"half observed":       {2, 4, 0.5},
		"all observed":        {4, 4, 1},
		"observed over total": {5, 4, 1},
		"negative observed":   {-1, 4, 0},
		"NaN observed":        {math.NaN(), 4, 0},
		"observed, no hours":  {1, 0, 0},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			a := &Allocation{
				CPUCoreHours:              tc.total,
				CPUCoreHoursUsageObserved: tc.observed,
				RAMByteHours:              tc.total,
				RAMByteHoursUsageObserved: tc.observed,
			}
			if got := a.CPUUsageCoverage(); got != tc.expected {
				t.Errorf("CPUUsageCoverage: expected %v; got %v", tc.expected, got)
			}
			if got := a.RAMUsageCoverage(); got != tc.expected {
				t.Errorf("RAMUsageCoverage: expected %v; got %v", tc.expected, got)
			}
		})
	}
}

// TestAllocation_UsageCoverage_SurvivesAdd checks that summing an Allocation
// with a usage measurement and one without leaves the existing fields as they
// were and reports how much of the sum was measured.
func TestAllocation_UsageCoverage_SurvivesAdd(t *testing.T) {
	gib := 1024.0 * 1024.0 * 1024.0
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	newAlloc := func(name string, s time.Time, hours float64, cpuUsage float64, observed bool) *Allocation {
		e := s.Add(time.Duration(hours * float64(time.Hour)))
		a := &Allocation{
			Name:                   name,
			Properties:             &AllocationProperties{Cluster: "cluster1", Namespace: "namespace1"},
			Window:                 NewClosedWindow(s, e),
			Start:                  s,
			End:                    e,
			CPUCoreHours:           2.0 * hours,
			CPUCoreRequestAverage:  2.0,
			CPUCoreUsageAverage:    cpuUsage,
			CPUCost:                2.0 * hours * 0.03,
			RAMByteHours:           4.0 * gib * hours,
			RAMBytesRequestAverage: 4.0 * gib,
			RAMCost:                4.0 * hours * 0.004,
		}
		if observed {
			a.CPUCoreHoursUsageObserved = a.CPUCoreHours
			a.RAMByteHoursUsageObserved = a.RAMByteHours
		}
		return a
	}

	t.Run("same hour, two pods", func(t *testing.T) {
		measured := newAlloc("cluster1/namespace1/pod1/c", start, 1, 1.0, true)
		unknown := newAlloc("cluster1/namespace1/pod2/c", start, 1, 0.0, false)

		sum, err := measured.Add(unknown)
		if err != nil {
			t.Fatalf("unexpected error: %s", err)
		}
		if !util.IsApproximately(sum.CPUCoreUsageAverage, 1.0) {
			t.Errorf("CPUCoreUsageAverage: expected 1.0; got %v", sum.CPUCoreUsageAverage)
		}
		if !util.IsApproximately(sum.CPUCoreRequestAverage, 4.0) {
			t.Errorf("CPUCoreRequestAverage: expected 4.0; got %v", sum.CPUCoreRequestAverage)
		}
		if !util.IsApproximately(sum.CPUUsageCoverage(), 0.5) {
			t.Errorf("CPUUsageCoverage: expected 0.5; got %v", sum.CPUUsageCoverage())
		}
		if !util.IsApproximately(sum.RAMUsageCoverage(), 0.5) {
			t.Errorf("RAMUsageCoverage: expected 0.5; got %v", sum.RAMUsageCoverage())
		}
	})

	t.Run("one pod, three hours then one hour", func(t *testing.T) {
		measured := newAlloc("cluster1/namespace1/pod1/c", start, 3, 1.0, true)
		unknown := newAlloc("cluster1/namespace1/pod1/c", start.Add(3*time.Hour), 1, 0.0, false)

		sum, err := measured.Add(unknown)
		if err != nil {
			t.Fatalf("unexpected error: %s", err)
		}
		// 1.0 core over 3 of 4 hours, with the fourth hour counted as zero.
		if !util.IsApproximately(sum.CPUCoreUsageAverage, 0.75) {
			t.Errorf("CPUCoreUsageAverage: expected 0.75; got %v", sum.CPUCoreUsageAverage)
		}
		if !util.IsApproximately(sum.CPUUsageCoverage(), 0.75) {
			t.Errorf("CPUUsageCoverage: expected 0.75; got %v", sum.CPUUsageCoverage())
		}
	})

	t.Run("clone and equal", func(t *testing.T) {
		measured := newAlloc("cluster1/namespace1/pod1/c", start, 1, 1.0, true)
		clone := measured.Clone()
		if clone.CPUCoreHoursUsageObserved != measured.CPUCoreHoursUsageObserved ||
			clone.RAMByteHoursUsageObserved != measured.RAMByteHoursUsageObserved {
			t.Errorf("Clone dropped usage observation fields")
		}
		if !measured.Equal(clone) {
			t.Errorf("expected clone to be equal")
		}
		clone.CPUCoreHoursUsageObserved = 0
		if measured.Equal(clone) {
			t.Errorf("expected Equal to compare CPUCoreHoursUsageObserved")
		}
		clone = measured.Clone()
		clone.RAMByteHoursUsageObserved = 0
		if measured.Equal(clone) {
			t.Errorf("expected Equal to compare RAMByteHoursUsageObserved")
		}
	})

	t.Run("sanitize NaN", func(t *testing.T) {
		measured := newAlloc("cluster1/namespace1/pod1/c", start, 1, 1.0, true)
		measured.CPUCoreHoursUsageObserved = math.NaN()
		measured.RAMByteHoursUsageObserved = math.NaN()
		measured.SanitizeNaN()
		if measured.CPUCoreHoursUsageObserved != 0 || measured.RAMByteHoursUsageObserved != 0 {
			t.Errorf("expected NaN usage observation fields to be reset to 0; got %v and %v",
				measured.CPUCoreHoursUsageObserved, measured.RAMByteHoursUsageObserved)
		}
	})

	t.Run("json", func(t *testing.T) {
		measured := newAlloc("cluster1/namespace1/pod1/c", start, 1, 1.0, true)
		b, err := json.Marshal(measured)
		if err != nil {
			t.Fatalf("unexpected error: %s", err)
		}
		for _, key := range []string{`"cpuCoreHoursUsageObserved":2`, `"ramByteHoursUsageObserved":4294967296`} {
			if !strings.Contains(string(b), key) {
				t.Errorf("expected JSON to contain %s; got %s", key, b)
			}
		}
	})
}

// TestAllocationSet_AggregateBy_UsageCoverageWithSharedIdle checks that
// sharing idle, which adds idle core-hours and byte-hours to each allocation,
// leaves usage coverage as it is without idle sharing.
//
// namespace1 has one pod with a usage measurement and one without.
// namespace2 has one pod with a usage measurement.
func TestAllocationSet_AggregateBy_UsageCoverageWithSharedIdle(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	newSet := func() *AllocationSet {
		newAlloc := func(namespace, pod string, observed bool) *Allocation {
			a := NewMockUnitAllocation("cluster1/"+namespace+"/"+pod+"/container1", start, day, &AllocationProperties{
				Cluster:   "cluster1",
				Namespace: namespace,
				Pod:       pod,
				Container: "container1",
			})
			if observed {
				a.CPUCoreHoursUsageObserved = a.CPUCoreHours
				a.RAMByteHoursUsageObserved = a.RAMByteHours
			}
			return a
		}
		idle := NewMockUnitAllocation("cluster1/"+IdleSuffix, start, day, &AllocationProperties{Cluster: "cluster1"})

		return NewAllocationSet(start, start.Add(day),
			newAlloc("namespace1", "pod1", true),
			newAlloc("namespace1", "pod2", false),
			newAlloc("namespace2", "pod3", true),
			idle,
		)
	}

	expCoverage := map[string]float64{"namespace1": 0.5, "namespace2": 1.0}
	coreHours := map[string]map[string]float64{}

	for name, opts := range map[string]*AllocationAggregationOptions{
		"idle not shared": nil,
		"idle shared":     {ShareIdle: ShareWeighted},
	} {
		t.Run(name, func(t *testing.T) {
			as := newSet()
			if err := as.AggregateBy([]string{AllocationNamespaceProp}, opts); err != nil {
				t.Fatalf("unexpected error: %s", err)
			}
			coreHours[name] = map[string]float64{}
			for namespace, exp := range expCoverage {
				a := as.Get(namespace)
				if a == nil {
					t.Fatalf("expected allocation for %s", namespace)
				}
				coreHours[name][namespace] = a.CPUCoreHours
				if !util.IsApproximately(a.CPUUsageCoverage(), exp) {
					t.Errorf("%s CPUUsageCoverage: expected %v; got %v", namespace, exp, a.CPUUsageCoverage())
				}
				if !util.IsApproximately(a.RAMUsageCoverage(), exp) {
					t.Errorf("%s RAMUsageCoverage: expected %v; got %v", namespace, exp, a.RAMUsageCoverage())
				}
			}
		})
	}

	// Make sure the second case did share idle hours into the namespaces.
	for namespace := range expCoverage {
		if coreHours["idle shared"][namespace] <= coreHours["idle not shared"][namespace] {
			t.Errorf("%s: expected shared idle to add core-hours; got %v with and %v without",
				namespace, coreHours["idle shared"][namespace], coreHours["idle not shared"][namespace])
		}
	}
}
