# devices-drive

Storage information for the [devices-*](https://github.com/jarvisfriends/devices-common)
family: physical disks and volumes as static values, usage and I/O rates as
dynamic ones. Windows + Linux, no cgo required.

| | basic | detailed | full |
|---|---|---|---|
| **static** | disk model, size, HDD/SSD, controller; volume filesystems | vendor, WWN, removability, partition counts | serial numbers |
| **dynamic** | per-volume total/free/used % | per-disk read/write B/s | cumulative I/O totals |

Sources: [ghw](https://github.com/jaypipes/ghw) for the disk inventory,
[gopsutil](https://github.com/shirou/gopsutil) for volumes and I/O counters.
Synthetic block devices (snap loops, LUKS/LVM views, zram, empty card
readers) are filtered out, and each exclusion is reported as a gap so a
short list is explainable. SMART health/temperatures are on the roadmap.

```console
$ devices-drive
$ devices-drive --level detailed --every 1   # watch I/O rates
$ devices-drive --tui
$ devices-drive --web :8080
```

MIT — see [LICENSE](LICENSE).
