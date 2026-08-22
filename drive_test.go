// Copyright (c) 2026 Jarvis Friends contributors
// SPDX-License-Identifier: MIT

package drive

import (
	"context"
	"testing"

	devices "github.com/jarvisfriends/devices-common"
)

func TestCategory(t *testing.T) {
	if got := New().Category(); got != "drive" {
		t.Fatalf("Category() = %q", got)
	}
}

func TestStaticFindsStorage(t *testing.T) {
	snap, err := New().Static(context.Background(), devices.Detailed)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Devices) == 0 {
		t.Fatalf("no disks or volumes found; gaps: %+v", snap.Gaps)
	}
}

func TestDynamicVolumeUsage(t *testing.T) {
	snap, err := New().Dynamic(context.Background(), devices.Basic)
	if err != nil {
		t.Fatal(err)
	}
	var withUsage int
	for _, d := range snap.Devices {
		if f, ok := d.Field("used_percent"); ok {
			v, _ := f.Float()
			if v < 0 || v > 100 {
				t.Errorf("%s used_percent = %v", d.ID, v)
			}
			withUsage++
		}
	}
	if withUsage == 0 {
		t.Error("no volume reported usage")
	}
}

func TestIORatesAppearOnSecondSample(t *testing.T) {
	c := New()
	ctx := context.Background()
	if _, err := c.Dynamic(ctx, devices.Detailed); err != nil {
		t.Fatal(err)
	}
	snap, err := c.Dynamic(ctx, devices.Detailed)
	if err != nil {
		t.Fatal(err)
	}
	var withRates int
	for _, d := range snap.Devices {
		if _, ok := d.Field("read_bps"); ok {
			withRates++
		}
	}
	// Not guaranteed on exotic platforms, but on Windows/Linux dev machines
	// the physical disk counters are always there.
	if withRates == 0 && len(snap.Gaps) == 0 {
		t.Error("second sample carried neither I/O rates nor an explaining gap")
	}
}

func TestNormalizeDiskID(t *testing.T) {
	if got := normalizeDiskID(`\\.\PHYSICALDRIVE0`); got != "PHYSICALDRIVE0" {
		t.Errorf("normalizeDiskID = %q", got)
	}
	if got := normalizeDiskID("nvme0n1"); got != "nvme0n1" {
		t.Errorf("normalizeDiskID = %q", got)
	}
}
