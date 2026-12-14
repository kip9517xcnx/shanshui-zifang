# The SSH session supplies this script on stdin. Only kernel counters and the
# capacity of the root filesystem are read; no privileged tools are required.
export LC_ALL=C
[ -r /proc/uptime ] || exit 1
read -r up rest < /proc/uptime && printf 'uptime %s\n' "$up"
awk '$1 == "cpu" {print; exit}' /proc/stat
awk '$1 == "MemTotal:" || $1 == "MemAvailable:" {print $1, $2}' /proc/meminfo
for device in /sys/block/*; do
    [ -r "$device/stat" ] || continue
    name=${device##*/}
    case "$name" in loop*|ram*|zram*|fd[0-9]*|sr[0-9]*) continue;; esac
    # Count whole leaf devices once, including virtual disks exposed to a VM.
    set -- "$device"/slaves/*
    [ -e "$1" ] && continue
    read -r reads merges sectors_read read_ms writes wmerges sectors_written write_ms pending busy_ms rest < "$device/stat" &&
        printf 'disk %s %s %s %s\n' "$name" "$busy_ms" "$sectors_read" "$sectors_written"
done
df -Pk / | awk 'NR == 2 {print "root", $4}'
