# Changelog

## Unreleased

- Lossless XML tree for Live sets: byte-identical round trip, Live-style layout for edited nodes.
- Container: gzip with Live's header, atomic writes, timestamped backups, refusal to write while Live runs or when the file changed since it was read.
- Id spaces (pointee and list-local), allocator, subtree cloning that remaps internal automation references.
- `alsctl inspect`, `alsctl validate`, `alsctl debug roundtrip`.
