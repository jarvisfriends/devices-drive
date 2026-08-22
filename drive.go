// Copyright (c) 2026 Jarvis Friends contributors
// SPDX-License-Identifier: MIT

// Package drive reports storage information for the jarvisfriends devices-*
// family: physical disks and their specs as static values, volume usage and
// I/O rates as dynamic ones. Works without cgo on Windows and Linux.
//
// Sources: ghw for the physical disk inventory (model, size, drive type,
// controller, serial), gopsutil for volumes, usage, and I/O counters.
// Synthetic block devices (snap loops, device-mapper views, zram) are
// filtered out the same way harvest's inventory does, and each exclusion is
// reported as a gap so a short list is explainable.
package drive

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/jaypipes/ghw"
	gdisk "github.com/shirou/gopsutil/v4/disk"

	devices "github.com/jarvisfriends/devices-common"
)

// Collector implements devices.Collector for the drive category.
type Collector struct {
	mu     sync.Mutex
	prevIO map[string]gdisk.IOCountersStat
	prevAt time.Time
}

// New builds the drive collector.
func New() *Collector { return &Collector{} }

// Category satisfies devices.Collector.
func (*Collector) Category() string { return "drive" }

// Static satisfies devices.Collector: the physical disk inventory plus the
// volume layout (mountpoints and filesystems), which dynamic usage samples
// later merge onto by ID.
func (*Collector) Static(ctx context.Context, level devices.Level) (devices.Snapshot, error) {
	snap := devices.Snapshot{Taken: time.Now()}

	block, err := ghw.Block(ghw.WithDisableWarnings())
	if err != nil {
		snap.Gaps = append(snap.Gaps, devices.Gap{Field: "disks", Reason: err.Error()})
	} else {
		disks, gaps := diskDevices(block, level)
		snap.Devices = append(snap.Devices, disks...)
		snap.Gaps = append(snap.Gaps, gaps...)
	}

	parts, err := gdisk.PartitionsWithContext(ctx, false)
	if err != nil {
		snap.Gaps = append(snap.Gaps, devices.Gap{Field: "volumes", Reason: err.Error()})
		return snap, nil
	}
	for _, p := range parts {
		d := devices.Device{ID: p.Mountpoint, Name: p.Device}
		d.Fields = append(d.Fields,
			devices.Str("fstype", "Filesystem", p.Fstype, devices.Static, devices.Basic))
		snap.Devices = append(snap.Devices, d)
	}
	return snap, nil
}

// diskDevices maps ghw's disk list into devices, dropping synthetic entries.
func diskDevices(block *ghw.BlockInfo, level devices.Level) ([]devices.Device, []devices.Gap) {
	var out []devices.Device
	var loops, mapped, ram, empty int

	for _, d := range block.Disks {
		name := normalizeDiskID(d.Name)
		switch {
		case strings.EqualFold(d.StorageController.String(), "loop") || strings.HasPrefix(name, "loop"):
			loops++
			continue
		case strings.HasPrefix(name, "dm-") || strings.HasPrefix(name, "md"):
			mapped++
			continue
		case strings.HasPrefix(name, "zram") || strings.HasPrefix(name, "ram"):
			ram++
			continue
		case d.SizeBytes == 0:
			empty++
			continue
		}

		dev := devices.Device{ID: name, Name: cleanUnknown(d.Model)}
		dev.Fields = append(dev.Fields,
			devices.Bytes("size", "Size", d.SizeBytes, devices.Static, devices.Basic),
			devices.Str("type", "Type", d.DriveType.String(), devices.Static, devices.Basic),
			devices.Str("controller", "Controller", d.StorageController.String(), devices.Static, devices.Basic),
		)
		if level >= devices.Detailed {
			if v := cleanUnknown(d.Vendor); v != "" {
				dev.Fields = append(dev.Fields, devices.Str("vendor", "Vendor", v, devices.Static, devices.Detailed))
			}
			if d.IsRemovable {
				dev.Fields = append(dev.Fields, devices.Bool("removable", "Removable", true, devices.Static, devices.Detailed))
			}
			if v := cleanUnknown(d.WWN); v != "" {
				dev.Fields = append(dev.Fields, devices.Str("wwn", "WWN", v, devices.Static, devices.Detailed))
			}
			if n := len(d.Partitions); n > 0 {
				dev.Fields = append(dev.Fields, devices.Int("partitions", "Partitions", int64(n), "", devices.Static, devices.Detailed))
			}
		}
		if level >= devices.Full {
			if v := cleanUnknown(d.SerialNumber); v != "" {
				dev.Fields = append(dev.Fields, devices.Str("serial", "Serial", v, devices.Static, devices.Full))
			}
		}
		out = append(out, dev)
	}

	var gaps []devices.Gap
	for _, g := range []struct {
		n      int
		reason string
	}{
		{loops, "%d loop device(s) excluded (snap images, not storage)"},
		{mapped, "%d device-mapper node(s) excluded (LUKS/LVM views of listed disks)"},
		{ram, "%d RAM-backed device(s) excluded (zram/ramdisk are memory)"},
		{empty, "%d zero-length device(s) excluded (empty card readers)"},
	} {
		if g.n > 0 {
			gaps = append(gaps, devices.Gap{Field: "disks", Reason: fmt.Sprintf(g.reason, g.n)})
		}
	}
	return out, gaps
}

// Dynamic satisfies devices.Collector: per-volume usage always, I/O rates at
// Detailed once a previous sample exists to difference against.
func (c *Collector) Dynamic(ctx context.Context, level devices.Level) (devices.Snapshot, error) {
	snap := devices.Snapshot{Taken: time.Now()}

	parts, err := gdisk.PartitionsWithContext(ctx, false)
	if err != nil {
		return snap, err
	}
	for _, p := range parts {
		usage, uErr := gdisk.UsageWithContext(ctx, p.Mountpoint)
		if uErr != nil || usage.Total == 0 {
			continue
		}
		d := devices.Device{ID: p.Mountpoint}
		d.Fields = append(d.Fields,
			devices.Bytes("total", "Total", usage.Total, devices.Dynamic, devices.Basic),
			devices.Bytes("free", "Free", usage.Free, devices.Dynamic, devices.Basic),
			devices.Pct("used_percent", "Used", float64(int(usage.UsedPercent*10))/10, devices.Dynamic, devices.Basic),
		)
		snap.Devices = append(snap.Devices, d)
	}

	if level >= devices.Detailed {
		ioDevs, gaps := c.ioRates(ctx, level)
		snap.Devices = append(snap.Devices, ioDevs...)
		snap.Gaps = append(snap.Gaps, gaps...)
	}
	return snap, nil
}

// ioRates turns cumulative I/O counters into per-disk byte rates. The first
// sample has nothing to difference against, so it reports totals only; every
// later sample carries rates. State lives on the collector, guarded for
// concurrent streams.
func (c *Collector) ioRates(ctx context.Context, level devices.Level) ([]devices.Device, []devices.Gap) {
	io, err := gdisk.IOCountersWithContext(ctx)
	if err != nil {
		return nil, []devices.Gap{{Field: "io", Reason: err.Error()}}
	}
	now := time.Now()

	c.mu.Lock()
	prev, prevAt := c.prevIO, c.prevAt
	c.prevIO, c.prevAt = io, now
	c.mu.Unlock()

	var out []devices.Device
	for name, stat := range io {
		id := normalizeDiskID(name)
		d := devices.Device{ID: id}
		if prev != nil {
			if p, ok := prev[name]; ok {
				secs := now.Sub(prevAt).Seconds()
				// Counters can reset on device rebinds; only report growth.
				if secs > 0 && stat.ReadBytes >= p.ReadBytes && stat.WriteBytes >= p.WriteBytes {
					d.Fields = append(d.Fields,
						devices.Num("read_bps", "Read", float64(stat.ReadBytes-p.ReadBytes)/secs, "B/s", devices.Dynamic, devices.Detailed),
						devices.Num("write_bps", "Write", float64(stat.WriteBytes-p.WriteBytes)/secs, "B/s", devices.Dynamic, devices.Detailed),
					)
				}
			}
		}
		if level >= devices.Full {
			d.Fields = append(d.Fields,
				devices.Bytes("read_bytes", "Read total", stat.ReadBytes, devices.Dynamic, devices.Full),
				devices.Bytes("write_bytes", "Write total", stat.WriteBytes, devices.Dynamic, devices.Full),
			)
		}
		if len(d.Fields) > 0 {
			out = append(out, d)
		}
	}
	return out, nil
}

// normalizeDiskID makes Windows and ghw spellings of the same disk agree so
// static inventory and dynamic counters merge onto one device row.
func normalizeDiskID(name string) string {
	name = strings.TrimPrefix(name, `\\.\`)
	return strings.TrimSpace(name)
}

// cleanUnknown drops ghw's literal "unknown" placeholder, which reads as a
// (false) fact once it lands in JSON.
func cleanUnknown(v string) string {
	v = strings.TrimSpace(v)
	if strings.EqualFold(v, "unknown") {
		return ""
	}
	return v
}
