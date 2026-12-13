package governor

import "testing"

const gib = int64(1) << 30

func TestMemoryThresholdsCanAlwaysRelease(t *testing.T) {
	for _, ceiling := range []int64{256 << 20, 768 << 20, gib, gib + 1, 2 * gib, 3 * gib, 117 * gib} {
		hold, release := MemoryThresholds(ceiling)
		if release > ceiling {
			t.Errorf("ceiling %d MiB: release threshold %d MiB is out of reach", ceiling>>20, release>>20)
		}
		if hold >= release {
			t.Errorf("ceiling %d MiB: hold %d MiB is not below release %d MiB", ceiling>>20, hold>>20, release>>20)
		}
	}
	if hold, release := MemoryThresholds(117 * gib); hold != gib || release != 2*gib {
		t.Errorf("a large machine should use the plain 1/2 GiB thresholds, got %d/%d MiB", hold>>20, release>>20)
	}
}

func TestTheReserveNeverTakesMoreThanHalf(t *testing.T) {
	if got := reserveFor(300*gib, 120*gib); got != 60*gib {
		t.Errorf("an oversized reserve gave %d GiB", got/gib)
	}
	if got := reserveFor(4*gib, 120*gib); got != 4*gib {
		t.Errorf("a normal reserve changed: %d GiB", got/gib)
	}
}
