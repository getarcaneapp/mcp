# What the Python builders did

The PyPI and NuGet packages up to v3.1.0 were built by
`scripts/build_pypi.py` and `scripts/build_nuget.py`, which this command
replaced. These files record what the scripts did, and the tests compare the
command with them.

| File | Content |
| --- | --- |
| `build_packages.json` | Runs of both scripts, at the tag v3.1.0, over stand-in binaries: the changes made to the tree before the run, the exit status, what was printed, and the files left in `out/` |
| `published_packages.json` | The 13 files of v3.1.0: the six wheels as pypi.org serves them, and the seven packages of nuget.org without the signature it adds |
| `python/` | One archive of each kind from the stand-in runs, as Python wrote it |

An archive is recorded by its entries, in order: every field of the header
except the size of the compressed data, and the size and SHA-256 of the
content. The compressed bytes are not compared: `compress/flate` and zlib
compress differently, and so do two versions of zlib. `python/` has the bytes,
to check that the headers written around them are the same.

In `build_packages.json`, `<base>` is the temporary directory of a run, whose
tree is in `<base>/root`. File contents in `repository`, `assets` and `changes`
are in base64. Of a traceback or a usage message only the last line is kept.

`RELEASE_PUBLISHED=<dir>` has `TestWriteArchive_PythonArchives_SameBytes` write
the 13 published files again too. The packages of nuget.org have to lose its
signature first, as `unsigned()` in `verify_archive.go` does.

The records are not written again. Both scripts are in the tree of the tag
v3.1.0, for a comparison that needs them. When the packages change on purpose,
the test that finds the difference names it: `TestBuildPyPI_Record_SameAsTheScript`
allows the `Generator` line, for example. The records are of packages under the
MIT License, as those up to v3.2.0 are, and both tests allow the license the
packages name since, BSD-3-Clause. They also have the repository's former
address, `github.com/jmrplens/arcane-mcp`: `readRecord` writes the present one
in its place, with the digests that change with it.
