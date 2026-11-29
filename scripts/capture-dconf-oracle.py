#!/usr/bin/python3
# Captures the dconf/GSettings oracle used by the dconf acceptance tests (development only, never shipped).
# Run with a clean environment so GSettings uses the system schemas and the given desktop:
#   env -i HOME=$HOME PATH=/usr/bin:/bin XDG_CURRENT_DESKTOP=ubuntu:GNOME \
#     /usr/bin/python3 scripts/capture-dconf-oracle.py <schema-dir>... > "$HOSTPRINT_DEVBOX_DATA/dconf/schemas-oracle.tsv"
# (the private, local-only data of the devbox tests: see internal/devboxtest).
# Output, one line per schema key: schema-id TAB path TAB key TAB type TAB default-as-printed
# (path is "-" for relocatable schemas). Defaults are printed like `dconf dump` prints values.
import sys, gi
gi.require_version("Gio", "2.0")
from gi.repository import Gio
src = Gio.SettingsSchemaSource.get_default()
for d in sys.argv[1:]:
    src = Gio.SettingsSchemaSource.new_from_directory(d, src, False)
nonrel, rel = src.list_schemas(True)
for sid in sorted(nonrel + rel):
    s = src.lookup(sid, True)
    path = s.get_path() or "-"
    for k in sorted(s.list_keys()):
        key = s.get_key(k)
        t = key.get_value_type().dup_string()
        print("\t".join([sid, path, k, t, key.get_default_value().print_(True).replace("\t", "\\t").replace("\n", "\\n")]))
