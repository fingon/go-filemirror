# FileMirror #

This is 1:1 replacement for my old tool from 1996 that I wrote in Perl which I have used it to keep configuration files in sync for the last 30 years.

The idea is simple:

```
filemirror [options] <target> <files...>
```

It will copy local files to remote ones (or local target), if they are more recent.

Copies preserve local owner/group/world read, write, and execute permissions. Remote-to-local copies retain the existing local permissions. Permission-only differences do not trigger a copy or permission update. Directory permissions, ownership, ACLs, and special mode bits are not preserved.

Remote ones are listed if they are more recent than the local one, but are not copied back by default. (This diverges from the original.)

## Target

The target can be:
- SSH target: `user@host`, `user@host:relativepath`, `user@host:/absolutepath`
- Local directory: `relativepath`, `/absolutepath`

## Options

- `-b, --bidirectional`: Also copy remote files to local if remote is newer
- `-f, --force`: In one-way mode, overwrite newer remote files that have a different size
- `--unidirectional`: In one-way mode, skip newer remote files with different sizes without prompting
- `-v, --verbose`: Enable verbose logging
- `-n, --dry-run`: Show what would be done without actually doing it

## Magic paths

At some point I realized that shell globbing <files> did not scale that well, so there is minor extension or two:

- `@` prefix means that file should not exist (e.g. `@foo` removes 'foo' file)

- `R:` path element means that anything after it is regexp that should match whole subtree (e.g. `dir/R:[a-z]+` matches `dir/foobar` but not `dir/foo.bar`)

- `*` globbing is supported in paths (e.g. `bar/*.foo` matches all `.foo` files under `bar/`)

## Why replace what (mostly) works?

- Perl is not really available anymore everywhere, and the original filemirror.pl required filedates.pl on the remote side to get the timestamps of the files

- Original did bidirectional sync, but unidirectional with option for bidirectional is safer (no way to poison the well from remote)

- Original does not handle new directories correctly (it just scp's files over blindly, resulting in 'foo/bar.txt' actually resulting in 'foo' file)

## Why not use <tool X/Y/Z>?

I am planning to write actually something more interesting going forward. But this is temporary solution which fixes the two annoyances, being drop-in replacement.

Knowing myself, this 'temporary solution' might be in use for years..
