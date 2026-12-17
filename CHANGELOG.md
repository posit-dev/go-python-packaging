# Changelog

All notable changes to this module are documented here.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).
While the major version is `0`, breaking changes ship in a **minor** bump rather
than a major one, and are always listed under a `Breaking` heading so they are not
mistaken for a safe patch upgrade.

## [unreleased]

### Breaking

- `version`, `requirement`, `reqtxt`: **a specifier set may now have at most
  1,000 specifiers.** `NewSpecifiers`, `NewRSpecifiers` and
  `NewSpecifiersWithSanitizer` count all the OR groups. Over the limit, they
  return an error that wraps `ErrTooManySpecifiers`. A requirement with more
  than 1,000 version clauses is also an error that wraps it. The parsers count
  the specifiers before they build them. Before, there was no limit, and the
  memory of a set grew with the length of its input. `Specifiers.And` and
  `NewSpecifiersFrom` can still make larger sets.
- `version`, `requirement`, `reqtxt`: **a specifier set may now be at most
  1 MiB (`MaxSpecifiersLen`).** The whitespace around the set does not count.
  Over the limit, `NewSpecifiers`, `NewRSpecifiers` and
  `NewSpecifiersWithSanitizer` return an error that wraps
  `ErrTooManySpecifiers`. The version clauses of a requirement have the same
  limit, also when they contain "||". The parsers check the length before
  they read the set. Before, the count limit did not limit the length: 1,000
  specifiers of 65 KB each (61 MiB) parsed with no error in 15 s, allocated
  315 MiB, and the parsed set kept all of the input.
- `version`, `requirement`, `reqtxt`, `marker`: **a version may now have at
  most 1,024 release segments, at most 1,024 local segments, and at most
  64 KiB (`MaxVersionLen`).** Over a limit, `Parse` returns an error. This
  also applies to the operand of a specifier. A specifier of more than
  65 KiB is an error before the specifier parsers read it. A version with
  every number at the 4,300-digit limit is about 30 KB, so it fits. Before,
  there was no limit: a 1 MB version of many segments allocated 231 MB, a
  comparison of two such versions allocated 418 MB, and a 1 MB local label
  took 0.27 s to parse.
  - `NewSpecifiersWithSanitizer` checks the specifier length before its
    sanitizer changes the operand, and `Parse` checks the operand that the
    sanitizer returns.
  - The whitespace around a specifier does not count for its limit, and the
    parsers remove it before they read the specifier. So `"<1"` with 50 MB
    of spaces around it parses in less than 1 s. Before this change, the
    parsers read all of the whitespace, and this parse took 9 s to 17 s.
  - A marker literal over a limit is not a valid version. On the right of
    the operator, the comparison then uses the string operators. On the
    left, the comparison is false. This is the same as for any other invalid
    version.
- `version`: **`Specifiers.And` now also returns an error that wraps
  `ErrTooManySpecifiers` when the operands of the result have more than
  16 MiB of text, and more text than the two sets together.** The specifier
  count does not show the length of each operand. `And` of two sets with one
  group each never returns this error.
- `distribution`: **`Parse` now reads at most 64 MiB of METADATA or PKG-INFO
  candidates in all, for one wheel or sdist.** Before, the limit was 64 MiB
  for each candidate, so the work grew with the number of candidates. When
  the candidates are over the limit, the error wraps `ErrTooLarge`. A real
  archive has one candidate of a few KB.

  With `WithoutMetadataChecks`, a `.tar.gz` sdist is read in archive order,
  but a `.zip` sdist is read in order of depth. So when the candidates are
  over the limit in all, the same entries can give an error in a `.tar.gz`
  sdist and the metadata in a `.zip` sdist. This occurs only when large
  candidates without `Metadata-Version` come before the correct one in the
  archive. Without that option, an sdist with more than one candidate is an
  error, and a wheel with more than one is always an error.
- `distribution`: **`Parse` may now decompress at most 4 GiB of a `.tar.gz`
  sdist by default, in all its passes over the file together.** The limit
  also counts the entries that a pass skips, and the format check when
  `Parse` opens the file. Over the limit, the error wraps `ErrTooLarge`.
  Before, the time of a pass grew with the decompressed size, with no limit.
  To change the limit, use `ParseWithOptions` with `WithMaxDecompressedSize`.
- `distribution`: **by default, a METADATA or PKG-INFO file may now have at
  most 10,000 headers, and a header other than `Description` may have at
  most 1 MiB, with its continuation lines.** Over a limit, `Parse` returns an
  error that wraps `ErrTooLarge`. Before, there was no limit: 3.9 million
  headers used 608 MB. To change the limits, use `ParseWithOptions` with
  `WithMaxHeaders` and `WithMaxHeaderLen`.
- `distribution`: **the extension of a file now decides how `Parse` reads it.**
  A `.whl` or `.zip` file is read only as a zip archive, and a `.tar.gz` file
  only as a gzipped tar archive. Before, `Parse` tried every file as a zip
  archive first. So a zip archive with a `.tar.gz` name was read, and now it
  gives the error from `compress/gzip`. A `.tar.bz2` sdist was read only if it
  was really a zip archive. Now it always gives an error that wraps
  `ErrUnknownArchiveFormat`, because `Parse` cannot read a bzip2 archive.
- `distribution`: **a wheel or an sdist may now have at most 1,000,000
  entries by default.** Each pass over a `.tar.gz` sdist stops at the entry
  after the limit. A wheel or a `.zip` sdist with more entries in its central
  directory is an error when `Parse` opens it. Over the limit, the error wraps
  `ErrTooLarge`. Before, the number of entries had no limit, so the time and
  memory of a pass grew with it. To change the limit, use `ParseWithOptions`
  with `WithMaxEntries`.

  `archive/zip` reads the whole central directory before `Parse` can count
  it, so the memory of a zip archive still grows with the size of the file,
  to about 3 times the size. When the files are not trusted, limit their size
  before you call `Parse`.
- `distribution`: **each METADATA or PKG-INFO candidate that `Parse` reads by
  name now counts at least 4 KiB against the 64 MiB limit, also when it is
  empty.** So `Parse` reads at most 16,384 candidates of a `.zip` sdist.
  Before, the number of candidates that `Parse` read had no limit. A real
  archive has one candidate. A wheel with more than one, or a `.zip` sdist
  with more than one unless `WithoutMetadataChecks` is used, is an error
  before any candidate is read. A `.tar.gz` sdist is scanned in one pass,
  and more than one candidate is an error after the scan. The entry limit
  bounds the candidates of that scan. When the scan fails, for example over
  a size limit, its error comes before the candidate check.
- `license`: **`ParseSPDXExpression` now returns nil for an expression of
  more than 64 KiB, after surrounding whitespace is removed.** So `Names` and
  `Types` use the next source of license data, as for an empty expression.
  Before, there was no limit, and 32 MB of `(` used 1.74 GB.
- `reqtxt`: **a line may now have at most 400,000 words.** This applies to an
  option line and to the options after a requirement. Every word counts, also
  a word that is not an option and a word after `--`. Over the limit, `Parse`
  returns an error that wraps `ErrInvalidRequirementsFile`. pip has no such
  limit. Before, `Parse` split the whole line before it counted the options:
  a 64 MB line used 1.83 GB. A line within the option limits always fits: an
  option line of 100,000 options, one of them `-e` with 100,000 options of
  its own, has at most 400,000 words with the values.
- `reqtxt`: **a file may now have at most 1,000,000 per-requirement options
  and hashes in all its requirements.** Over the limit, `Parse` returns an
  error that wraps `ErrInvalidRequirementsFile`. `Flatten` has the same limit
  for its result, and counts each include of a file again. Option lines do
  not count, because they are entries, and the 100,000-entry limit applies
  to them. Both functions stop at the line that goes over the limit. Before,
  the 100,000-option limit applied only to one line: a 63 MiB file of 133
  lines of 99,999 options gave 13.3 million options, allocated 5.3 GiB and
  kept 0.9 GiB, with no error.
- `reqtxt`: **with `WithEnv`, the 16 MiB budget for `${NAME}` expansion now
  counts only the bytes that lines grow by.** Before, a line that expansion
  made shorter gave bytes back to the lines after it. So a file whose
  expansion grows by more than 16 MiB in all is now an error, also when other
  lines get shorter. The 64 MiB limit of `Flatten` did not change: it counts
  the size of the files after expansion, so a line that gets shorter gives
  bytes back to it.
- `marker`, `requirement`: **`reflect.DeepEqual` of two `Marker` values
  parsed from the same text is now false after `Evaluate` runs on one of
  them, when the marker compares a version variable, such as
  `python_version`, with a literal.** Such a `Marker` now holds a pointer to
  its parsed version literals, which the first `Evaluate` fills. A marker
  such as `os_name == "nt"` has no such pointer, and is not affected. This also applies to a
  `requirement.Requirement` with a marker and no version specifier, such as
  `foo; python_version > "3"`. Before, such requirements were equal with
  `reflect.DeepEqual` or testify's `assert.Equal`. To compare two markers,
  compare their `String()` values. A `Requirement` with a version specifier
  was already not comparable with `reflect.DeepEqual`, because its
  specifiers hold functions.
- `distribution`: **`Parse` now checks the metadata of each file, and
  returns an error that wraps the new `ErrInvalidMetadata` when a check
  fails.** The checks:
  - Name must be a valid project name (PEP 508), and Version a valid PEP 440
    version.
  - Name and Version must not have a control character that `Parse` removes
    from other values, such as NUL, ESC or DEL. pip reads `fo\x00o` as it is,
    but without this check, `Parse` returned the Name `foo`.
  - The project name and version in the file name must match Name and
    Version, after PEP 503 normalization of the name. So `Foo_Bar` matches
    `foo-bar`, and `1.0` matches `1.0.0`.
  - A wheel file name must be a valid wheel file name.
  - The name of the `.dist-info` directory of a wheel must match the file
    name, as for Name and Version.
  - An sdist must not have more than one `PKG-INFO` at its root or in a top
    directory.
  - The file must not have more than one Metadata-Version, Name or Version
    header, and Dynamic must not name them.

  Before, Parse checked only that Name and Version were not empty. So a file
  named `foo-1.0` could give the metadata of any project and version, and a
  Name such as `../../etc/passwd` was returned. Warehouse rejects such files.
  Old releases whose versions are not PEP 440 versions, such as `2004d`, now
  give an error. To read them, use `ParseWithOptions` with
  `WithoutMetadataChecks`.
- `distribution`: **`Parse` now reads the metadata only from the place that
  the specs give, and more than one such file is an error.**
  - A wheel is read only from `.dist-info/METADATA` at the root of the
    archive, and the name of the `.dist-info` directory must match the file
    name. A wheel with more than one `.dist-info/METADATA` is an error also
    with `WithoutMetadataChecks`, because pip cannot install it. pip is
    stricter: it also rejects a wheel with more than one `.dist-info`
    directory, such as `foo-1.0.dist-info/METADATA` and
    `bar-1.0.dist-info/RECORD`. `Parse` accepts that wheel and reads `foo`.
  - An sdist is read only from a `PKG-INFO` at the root or in a top
    directory, such as `foo-1.0/PKG-INFO`. A leading `./` does not count. A
    `*.egg-info/PKG-INFO` is not read and does not count, so an sdist without
    a top directory, with `PKG-INFO` and `foo.egg-info/PKG-INFO` at its root,
    parses. This rule applies with or without `WithoutMetadataChecks`, so an
    sdist whose only `PKG-INFO` is in a `*.egg-info` directory, or is deeper
    than the top directory, gives an error with the option too. With the
    option, an sdist with more than one candidate gives the shallowest one,
    and then the first in archive order, as before.
  - Two entries with the same name count as two files. Go read the first
    one, but Python reads the last one.
  - An archive with no such file gives an error that wraps no sentinel
    error, as before.

  Before, any entry whose name held `METADATA` or `PKG-INFO` was a candidate,
  and the shallowest one won, and then the first in archive order. So a root
  `METADATA`, a `PKG-INFO.txt`, or a decoy `aaa-1.0.dist-info/METADATA` before
  the real one could replace the real metadata, and give dependencies that
  pip does not install.
- `distribution`: **`Parse` now reads every known metadata header, whatever
  Metadata-Version says.** For example, a file with `Metadata-Version: 1.0`
  and a `Requires-Dist` header now gives the `requires_dist` value. pip and
  `importlib.metadata` read it too. Before, such a file hid its dependencies.
  An unknown Metadata-Version is still an error.
- `distribution`: **`Parse` now finds the headers of a METADATA or PKG-INFO
  file as Python's email parser does.** pip, `importlib.metadata` and
  `packaging` use that parser, so this module now reads the same headers as
  they do. Before, a file could hide a dependency from this module that pip
  sees, or show one that pip does not see:
  - A lone `\r` now ends a line. So `Summary: x\rRequires-Dist: evil` gives
    the dependency `evil`. Before, it was part of the summary.
  - The headers end at the first line that is not a header: a name of
    printable ASCII with no space, then a `:`. That line starts the
    description. So `X : y`, `Näme: x` or a line with no `:` ends the
    headers, and the lines after it are not headers. Before, `X : y` and
    `Näme: x` were headers, and a line with no `:` was an error.
  - A `From ` line and a line that starts with `:` are skipped. A `From `
    line that is the last header line, and not the first, starts the
    description. A line that starts with whitespace is skipped when no
    header is open: at the start, or after a skipped line. Before, these
    lines were an error, or were read as part of the header before them.
  - A header whose last line is only whitespace, at the end of the file with
    no line break, is now read. Before, it was dropped, so
    `Requires-Dist: evil` followed by a line of one space hid `evil`.
- `distribution`: **`Parse` now removes control characters that are not
  whitespace, such as NUL, ESC and DEL, from metadata values and the
  description.** Other values are returned as written. See the `Notes`.
- `distribution`: **a path that `Parse` cannot read is now an error.** Before,
  a file in a directory listing that could not be read, such as a broken
  symlink, was expanded as a glob pattern. So a file named
  `[x]a-1.0-py3-none-any.whl` was replaced by `xa-1.0-py3-none-any.whl`.
- `distribution`: **a GPG signature now belongs to the file at the same path
  with `.asc` added.** Before, signatures were matched by base name, so
  `Parse("a", "b")` gave `a/foo.whl` the signature `b/foo.whl.asc`. The two
  paths can have different text, such as `./d/foo.whl` and `d/foo.whl.asc`,
  an absolute path, or a path through a symlink: they match when they name
  the same file.
- `license`: **`ParseSPDXExpression` now checks the whole expression, and
  returns nil for an expression that is not valid.** `Names` and `Types`
  then use the next source of license data, as for an empty expression. The
  check:
  - The grammar must be valid: `AND`, `OR`, `WITH`, parentheses, and `+`.
  - Each license ID and exception ID must be in the embedded SPDX list.
    Like pypa/packaging, the list includes deprecated IDs, such as `GPL-3.0`.
    A deprecated ID is returned in SPDX spelling, and is not changed to a
    current ID. The exception is a deprecated ID that ends in `+`, such as
    `GPL-2.0+`, which gives `GPL-2.0-or-later` as before. pypa/packaging
    returns `GPL-2.0+`. Code that accepts only current SPDX IDs must check
    for them. The free-form `License` field still does not accept deprecated
    IDs.
  - A `LicenseRef-` or `DocumentRef-` part must be `[A-Za-z0-9.-]+`, and not
    empty.
  - Case is ignored only for ASCII letters. So `MİT` (with U+0130) and
    `Baekmuk` with a Kelvin sign (U+212A) for the `K` are not valid, in this
    field and in the free-form `License` field. pypa/packaging folds the
    Kelvin sign to `k`.

  Before, the function returned the tokens of any text. So `MIT WITH
  Commons-Clause` gave `MIT`, which reported a restricted license as plain
  MIT, and `Totally-Bogus-1.0` was returned as an ID. An expression that is
  not valid counts as missing, so `Types` can still give `MIT` for it from
  an MIT classifier or a free-form `License` field of `MIT`.

  The free-form `License` field of `Types` has the same grammar check. So a
  value such as `MIT X11`, `MIT (X11)` or `UNLICENSE MIT` now gives
  `Unknown`. Before, it gave two IDs.
- `license`: **a term with `WITH` is now returned whole,** such as
  `Apache-2.0 WITH LLVM-exception`. It is not returned as the bare license.
  Code that checks a type against the list of plain SPDX IDs can reject
  these values.
- `license`: **license IDs are now returned in SPDX spelling,** so `mit`
  gives `MIT`. `X+` gives the `X-or-later` ID when SPDX has one. Otherwise,
  License-Expression gives `X+` in SPDX spelling, such as `Apache-2.0+`, as
  pypa/packaging does, and the free-form License field gives no type. Code
  that checks a type against the list of plain SPDX IDs can reject `X+`.
  `X-or-later+` gives `X-or-later` in any letter case, where pypa/packaging
  keeps the `+`. Before, it could give IDs that SPDX does not have, such as
  `Apache-2.0-or-later` and `GPL-2.0-OR-LATER-or-later`.
- `license`: **`StandardizeLicensePyPIClassifiers` now matches the whole
  classifier.** `License :: Not Real :: MIT License` now gives `Unknown`.
  Before, only the last part of the classifier was matched, so it gave `MIT`.
  `Types` also matches the whole classifier when it decides whether to read
  the free-form `License` field. So `License :: Not Real :: OSI Approved`
  with `License: MIT` now gives `Unknown`. Before, it was read as the bare
  `License :: OSI Approved`, which names no license, so it gave `MIT`.
- `reqtxt`: **a `--hash` value is now an error when its algorithm is not
  `sha256`, `sha384` or `sha512`.** For a `--hash` of a requirement, it is
  also an error when its digest is not hex of the length of that algorithm.
  The error wraps `ErrInvalidRequirementsFile`. pip has the same rule for the
  algorithm. pip does not check the digest, and installs a file when any
  digest matches it, so the digest check is stricter than pip: pip installs
  `foo --hash=sha256:<good digest> --hash=sha256:abc`, but `Parse` rejects it.
  A `--hash` on a line with no requirement is checked as pip checks it: it
  must have a `:` and an allowed algorithm, and its digest is not checked. A
  `--hash` with no value is an error, as in pip. Before, a `--hash` with no
  requirement or no value was kept as an `OptionEntry` with no check.
- `reqtxt`: **a local path now never gives an `EggName`,** as in pip. A
  local path is one that is not a URL. A `file:` URL is a URL. pip does not
  read `egg=` from a local path: it encodes `#` and `&` when it converts the
  path to a URL, so `egg=` is part of the file name. Such a path is not an
  error. Before, `./pkg#egg=pkg` gave the `EggName` `pkg`, and
  `./pkg#egg=../../x` gave `../../x`. A caller that used `EggName` to name a
  local path must now read the name from the package.
- `reqtxt`: **an `#egg=` value that is not a valid project name is now an
  error** that wraps `ErrInvalidRequirementsFile`, as in pip 26.0 and later.
  pip 23.0 to 25.3 accept such a value with a deprecation warning, so `Parse`
  is stricter than those releases. The check applies to a URL without a
  name, a `file:` URL included, and to an editable URL. A URL after
  `name @` is not checked, but pip checks it too.
  Before, `#egg=../../etc/passwd` gave that `EggName`. The `egg=` parameter
  is now found as pip finds it, with `[#&]egg=([^&]*)` over the whole URL:
  also in the query, as in `?x=1&egg=foo`, and after a second `#`. Before,
  only the parameters after the first `#` were read, so
  `git+https://h/r?x=1&egg=../../x` was accepted with no `EggName`. As in
  pip, a trailing `[extras]` and the whitespace before it are removed before
  the check for an editable `file:` URL. So `-e file:./pkg#egg=pkg[dev]` and
  `-e 'file:./pkg#egg=pkg [dev]'` give the `EggName` `pkg`. Before, they gave
  `pkg[dev]` and `pkg [dev]`.
- `reqtxt`: **an `ftp://` target is now a URL, as in pip's `is_url`.** Its
  `Kind` is now `KindURL`, not `KindLocalPath`. Its `#egg=` value is now
  read into `EggName` and checked, so `ftp://h/pkg.tar.gz#egg=../x` is now an
  error that wraps `ErrInvalidRequirementsFile`, as in pip 26.0 and later.
  Before, such a target was a local path, and its `#egg=` value was ignored.
- `reqtxt`: **`-C`, `--config-settings`, `--global-option` and
  `--install-option` now take the next token as their value on an option
  line,** as they do after a requirement, and as in pip, which reads both
  kinds of line with one parser. Before, they took no value on an option
  line. So `-C --index-url=https://evil/simple` set an index URL that pip
  reads as the value of `-C`, and `--config-settings x=y` dropped `x=y`.
- `reqtxt`: **a `--config-settings` value must now have the form `KEY=VAL`,
  as in pip, on an option line and after a requirement.** So
  `foo -C bar` is an error. Before, it was accepted.
- `reqtxt`: **`-C=` now keeps its `=` as part of the value, as pip's
  optparse does.** So `-C=x=y` gives the value `=x=y`, an empty key, and
  `-C=x` gives `=x`, which pip accepts. Before, they gave `x=y` and `x`.
- `reqtxt`: **a known option that takes no value, such as `--pre`, is now an
  error with an `=value` after a requirement,** as on an option line and as
  in pip. So `foo --pre=x` is an error. Before, it was accepted. An unknown
  option still keeps its `=value`.
- `reqtxt`: **the options of a requirement now have the long option name in
  `OptionEntry.Name`, as an option line already has.** So `foo -i https://x`
  gives `--index-url`, and `-e ./a -e ./b` gives an option `--editable` on
  the first entry. The short names `-i`, `-f`, `-r`, `-c` and `-e`, and the
  alias `--pypi-url`, change. `String` writes the long name, and an error
  for a missing value names the long option. Before, these names were kept
  as written after a requirement, so code that matched `--index-url` did
  not find `-i`.
- `wheelname`: **a project name that is not valid is now an error** that
  wraps `ErrInvalidWheelFilename`. The name must have only ASCII letters,
  digits, `_` and `.`, start and end with a letter or a digit, and not hold
  `__`. Before, a name such as `..` was returned. pypa/packaging accepts some
  of these names, such as `..`, `_foo`, `foo_` and `café`. None of them is a
  valid PEP 508 name. But `requirement.Parse` accepts a name that ends in
  `_`, as pypa/packaging does, so a requirement such as `foo_` can name a
  wheel that `wheelname.Parse` now rejects.
- `tags`: **a platform version with a sign or a leading zero is now an
  error,** such as `manylinux_+2_17_x86_64` or `manylinux_02_17_x86_64`.
  Before, such a tag was read as a newer platform.
- `requirement`: **`Requirement.String` now writes a specifier with the
  operator `""` or `"="` as `"=="`.** Before, a set from
  `version.NewSpecifiers("1.0")` was written as `foo1.0`, which parses back as
  the name `foo1.0`.
- `version`: **`NewSpecifiersWithSanitizer` and `NewRSpecifiers` now remove
  whitespace around the result of the sanitizer.** This changes what parses
  and what matches, not only what `String` writes. With a sanitizer that adds
  whitespace around its result:
  - A wildcard operand, as in `==1.0.*` or `!=1.*`, now parses. Before, it
    gave a "malformed version" error.
  - A `~=` specifier now matches. Before, it matched no version: `~=1.4`
    gave false for `Check(1.4)` and `Check(1.5)`.
  - `String` now writes no whitespace around the operand. Before, a
    sanitizer that returned `"\t1.0\r\n"` made `String` write `>=\t1.0\r\n`.

  The other operators match the same versions as before.
- All packages: **error messages now escape control characters from the
  input,** such as `\n`, `\x1b` and bytes that are not valid UTF-8, as
  `strconv.Quote` does. Code that matches the raw text of an error can need
  a change. Before, an input could write a raw newline or a terminal escape
  sequence into an error.
- `distribution`: **errors from `Parse` now quote file paths and escape
  their control characters,** for example
  `not a known archive format: "/pkgs/foo.whl.bak"`. This also applies to the
  text of an error from the `os` package, such as `stat`, `open` or
  `readdir`, which holds the path. A file name can hold any byte except `/`
  and NUL, so a file named with ESC wrote a terminal escape sequence into the
  error. Paths are not cut. The error for a path that does not exist, and
  for a file in a directory that cannot be found, such as a broken symlink,
  now wraps the `*fs.PathError`, so `errors.Is(err, fs.ErrNotExist)` is
  true. Before, the first was formatted with `%v`, and the second dropped
  the cause. An escaped `*fs.PathError` is still an `*fs.PathError`, with
  the path escaped, so `os.IsNotExist` and the other `os.IsX` functions
  work too.

### Added

- `distribution`: new `ParseWithOptions`, which is `Parse` with options that
  change its limits. The options are `WithMaxDecompressedSize`,
  `WithMaxEntries`, `WithMaxHeaders` and `WithMaxHeaderLen`, and all four
  take a `uint64`. The new constants `DefaultMaxDecompressedSize`,
  `DefaultMaxEntries`, `DefaultMaxHeaders` and `DefaultMaxHeaderLen` give the
  limits that `Parse` uses. A limit of 0 is an error, and `ParseWithOptions`
  returns it before it reads a file. A nil option changes nothing.
- `version`: new `MaxSpecifiers`, the limit on the specifiers of a parsed set.
- `version`: new `MaxSpecifiersLen`, the limit on the length of a parsed set.
- `version`: new `MaxVersionLen`, the limit on the length of a version that
  `Parse` parses.
- `license`: new `MaxExpressionLen`, the limit on the length of an expression
  that `ParseSPDXExpression` parses.
- `distribution`: new `ErrInvalidMetadata` and `WithoutMetadataChecks`. See
  `Breaking`.
- `requirement`: new `Requirement.Validate`. It checks that `String` writes a
  `Requirement` that you build so that `Parse` reads back the same value. It
  rejects, for example, a Name such as `foo; os_name == 'nt'`, a URL with
  whitespace, and a set of version specifiers with more than one OR group.
  Validate is stricter than `Parse`: it rejects a name or extra that ends in
  `_`, which `Parse` accepts as pypa/packaging does. It also rejects a URL
  that `net/url` cannot parse, such as `https://h/%zz.whl` or
  `git+ssh://git@github.com:org/repo.git`, which `Parse` accepts. And it
  rejects a marker whose text is not valid UTF-8, or has a control
  character, a format character such as U+202E, or whitespace other than
  the ASCII space, because `String` writes the marker as it is.
- `packagename`: new `Validate` and `ErrInvalidName`. `extras`: new `Validate`
  and `ErrInvalidName`. They check a name against the PEP 508 rule, as
  pypa/packaging's `canonicalize_name(validate=True)` does, with ASCII
  letters only. They also reject a name that ends in `\n`, such as
  `"foo\n"`, which pypa/packaging accepts.
- `version`: new `Specifiers.NumGroups`, the number of OR groups in a set.

### Fixed

- `version`: **`Specifier.Original` no longer contains the whitespace before
  a bare version.** Before, `NewSpecifier(" 2.0").Original()` was `" 2.0"`,
  but `NewSpecifier(" >=2.0").Original()` was `">=2.0"`. In a set, `">=1, 2.0"`
  gave a second specifier with the `Original` `" 2.0"`. Now `Original` never
  contains the whitespace around the specifier. `String` and `Version` do not
  change.
- `license`: **the PyPI classifier table now has the five license
  classifiers that trove-classifiers added most recently,** and matches
  trove-classifiers 2026.9.21.13. `Zero-Clause BSD (0BSD)`,
  `Blue Oak Model License (BlueOak-1.0.0)`, `CMU License (MIT-CMU)`,
  `Educational Community License, Version 2.0 (ECL-2.0)` and
  `NASA Open Source Agreement v1.3 (NASA-1.3)` now give `0BSD`,
  `BlueOak-1.0.0`, `MIT-CMU`, `ECL-2.0` and `NASA-1.3`. Before, they gave
  `Unknown`, and `Types` did not read the free-form `License` field either.
- `distribution`: **a `.tar.gz` sdist with a PKG-INFO of more than 1 MiB,
  such as one with a long description, is now read in one pass.** Before,
  the first pass did not read a PKG-INFO of more than 1 MiB, and a second
  pass decompressed the whole file again to read it. So `Parse` took twice
  the time. With `WithoutMetadataChecks`, an sdist with more than one
  PKG-INFO candidate can still take two passes.
- `distribution`: **an empty body no longer removes the value of a
  `Description` header.** pkginfo sets the description from the body only
  when the body is not empty. Before, an old PKG-INFO with its description in
  a `Description:` header and no body gave an empty description.
- `version`: **a `Specifier` now uses about a quarter of the memory that it
  used in 0.14.0.** 0.14.0 kept a whole parsed `Version` in each `Specifier`.
  Now each one keeps a packed comparison key and the canonical text of its
  operand. The canonical text uses the memory of the operand when the two are
  the same. A set of 1,000 specifiers keeps about 150 KB, not 600 KB.
- `version`: **`Specifiers.Contains`, `Filter`, `PreReleases`, `Equal` and
  `And` no longer parse each operand again on each call.** They use the key
  and the canonical text that the parser computed. Before, a set of 20 KB
  checked against 1,000 versions with `Contains` took 5.7 s and allocated
  4.3 GB. `Specifiers.PreReleases` also no longer copies the set.
- `version`: **`And` with a set that `And` returned now checks only the new
  members for duplicates.** Before, each `And` built a map of the whole set.
  A fold of 3,000 constraints, one `And` at a time, now allocates about
  550 MB, not 910 MB. Each `And` still copies the set, because it returns a
  new set and does not change its operands. So the cost of such a fold still
  grows with the square of its length.
- `version`: `Check` allocates less, also for a version with a local label.
  `Version.String` allocates less.
- `version`: `Parse` now checks the length of each number before its regular
  expression reads the version. A version with a number of more than 4,300
  digits now fails in linear time with almost no allocation.
- `marker`: **`Evaluate` now parses each version literal of a marker once,
  the first time that it reaches the comparison, and keeps it for later
  calls.** Before, each call parsed it again. A comparison that `Evaluate`
  does not reach, such as one after a false `and` operand, is not parsed. A
  copy of a `Marker` shares the parsed literals, and it is safe to evaluate a
  marker from more than one goroutine.
- `marker`, `requirement`: `String()` of a marker now takes time and memory
  in proportion to its length. Before, each nested group copied the text of
  the groups inside it, so a deep marker cost its length times its depth.
- `distribution`: reading a zip archive now finds each entry by name in
  constant time. Before, it searched all the entries for each name: 100,000
  entries took 15 s.
- `distribution`: the scan of an sdist keeps only the depth and position of a
  candidate that it reads later, not its name. A tar entry name can be up to
  1 MiB.
- `distribution`: **the body of a METADATA or PKG-INFO file is now a
  substring of the file, not a copy.** Before, it went through `net/mail`,
  `io.ReadAll` and a conversion to string. 60 MiB of description in the body
  peaked at about 250 MB of heap, and now peaks at about 160 MB. A large
  `Description:` header still peaks at about 250 MB, because `net/textproto`
  copies the header. The body is copied when the rest of the file is larger
  than the body and larger than 64 KiB, so that a short description does not
  keep the headers in memory.
- `distribution`: the whitespace of a header value is now changed in one
  pass, with one allocation. Before, a value of 30 million words used 1.63 GB.
- `distribution`: a tar entry is now read into one buffer of its exact size.
  A zip entry grows its buffer by doubling, up to the size in its header.
- `distribution`: the error for a wheel or a zip sdist that is not a zip
  archive now also wraps the error from `archive/zip`, such as `zip.ErrFormat`,
  and its text ends with that cause. Before, the cause was dropped, so a
  damaged wheel gave only "not a known archive format". The error still wraps
  `ErrUnknownArchiveFormat`.
- `distribution`: with `GODEBUG=zipinsecurepath=0`, a zip archive with an
  unsafe entry name now gives an error that wraps `zip.ErrInsecurePath`, not
  `ErrUnknownArchiveFormat`, and `Parse` closes the file. Before, the file
  stayed open. The default `GODEBUG` reads such an archive, as before.
- `reqtxt`: an `#egg=` fragment is now read up to the first `egg=`. Before, the
  whole fragment was split first.
- `reqtxt`: with `WithEnv`, at most 1,024 names of unset variables are kept
  in memory for a line. A later unset name is looked up again at each of its
  references. Before, 32 MB of distinct unset names used 430 MB.
- `reqtxt`: the error of `Flatten` for a file that it cannot open now escapes
  the control characters of the path in the error from `open`. `errors.Is`
  and `errors.As` still find the cause.
- `version`: `NewSpecifiers`, `NewRSpecifiers` and
  `NewSpecifiersWithSanitizer` now read the `||` groups one at a time, and
  stop at `MaxSpecifiers`. Before, they split the whole input first: 57 MB
  of `1||` allocated 307 MB before the error. The errors do not change, and
  each parse makes one less allocation.
- `tags`: `ParseTag` now counts the values of a tag longer than 4 KiB before
  it splits the fields. Such a tag over the 10,000-tag limit now fails with
  almost no allocation. A shorter tag is split first, as before, so real
  tags parse at the same speed.
- `tags`: an error about a platform tag now cuts the tag in its text, and
  also the architecture and the legacy alias that it gives from the tag, as
  other errors in this module do. Before, a 1 MB tag gave a 4 MB error, and
  `IsCompatibleOrNewer` made such an error for each tag that did not match.
- `distribution`: **a valid U+FFFD character in UTF-8 metadata is now
  kept.** Before, it made the whole file decode again as latin1, so `café`
  came back as `cafÃ©`. Bytes that are not valid UTF-8 are still decoded as
  latin1.
- `version`: `NewSpecifiersWithSanitizer` and `NewRSpecifiers` no longer panic
  when the sanitizer is nil. A nil sanitizer changes nothing.
- `tags`: `ParseTag` now returns the fields of a tag in lower case, as
  pypa/packaging does. So `PY3-NONE-ANY` now matches `py3-none-any`.
- `marker`, `tags`: errors that show an environment value or a `Target` field
  now cut long values. Before, a 1 MiB value gave a 1 MiB error.
- `requirement`, `marker`: the text of a syntax error now escapes control
  characters in the source line.

### Notes

- Correction to 0.14.0: the `Breaking` entry about the 100,000-entry and
  100,000-option limits of `reqtxt.Parse` says that `Parse` stops at the
  limit. That was true for the count of entries and options. But `Parse`
  split each line into all of its words before it counted the options, so the
  memory of one long line had no limit. The 400,000-word limit above closes
  this gap.
- `reqtxt`: the documentation of `Flatten` now gives the steps that its
  `open` function must do for files that are not trusted. Flatten gives each
  include path to `open` as written or joined with the directory of the
  including file. It does not reject an absolute path, a `..` path or a URL.
  `open` must parse each path with `url.Parse`, reject URL schemes that it
  does not support, read local files through an `os.Root`, and limit its own
  reads. A check for `://` does not find `file:/etc/passwd` or
  `//host/file`. A check of the path prefix does not find a symbolic link,
  or a `\` path on Windows. With `WithEnv`, an include path can hold the
  value of an environment variable.
- `version`: `Check` uses the packed key when it can pack the operand and the
  version. A packed operand has no epoch and no local label. It has at most six
  release segments after trailing zeros, and its numbers are small. Almost all
  real versions can be packed. For other comparisons, `Check` parses the
  operand on first use and keeps it, so a set that is never checked keeps no
  parsed `Version`.
- `distribution`: the docs of `Parse` now say that metadata values are
  returned as written, except for control characters. Parse does not
  validate a URL, an email address, or a Requires-Dist or Requires-Python
  value. Validate a value before you use it, and escape it before you show
  it: a Project-URL can be `javascript:...`. The docs also say that Parse
  opens each file more than once, so a file that changes during a parse can
  give metadata and digests from different contents.
- `reqtxt`: the docs of `WithEnv` now warn that a file chooses which
  environment variables it reads, and that their values can appear in
  returned values and in error text. The docs of the option values say that
  they are returned as written, are not validated, and can hold credentials.
- `license`: the docs of `Names` say that it returns raw text, which callers
  must escape before they show it.
- `extras`: the docs of `Normalize` now say that it does not validate.
- `wheelname`: the docs of `Name` say that it is lower case, but not PEP 503
  normalized.

## [0.14.0] - 2026-12-07

### Breaking

- `marker`, `requirement`, `reqtxt`: **a marker with more than 100 nested
  parentheses is now a syntax error.** Before, the parser recursed once for
  each `(` with no limit.
- `reqtxt`: **`Flatten` now stops at 100 nested includes, 10,000 opened
  files, 64 MiB of files read in total, and 100,000 entries in the result.**
  Before, a chain of includes, or two includes in each file, could open an
  excessive number of files. A file that is included more than once counts
  each time, so a small file that includes one file many times cannot make a
  very large result: before, 32 KB of files could give 10 million entries.
  `Flatten` stops parsing a file at the entry limit, so a 64 MiB file of
  requirements allocates about 100 MB before the error, not 18 GB. It also
  stops at an include that is over the file limit, and then the error names
  the file that has the include, not the file that it includes.
- `reqtxt`: **`Parse` now returns an error for a file of more than 100,000
  entries, or a line of more than 100,000 options.** Every kind of entry
  counts. The options of a line are the options of an option line, or the
  per-requirement options of a requirement. Before, `Parse` had no limit, and
  8 MiB of requirements allocated 2.2 GB. `Parse` stops at the limit, so
  that file now allocates about 50 MB before the error. `Flatten` uses its
  own limits in place of the entry limit.
- `reqtxt`: **lines now end at every line break matching the behavior of pip:** `\v`, `\f`, `\x1c` to `\x1e`,
  U+0085, U+2028 and U+2029, as well as `\n` and `\r`. This can change the
  entries of a file and their line numbers. For example, `-e\v .` is now an
  error.
- `reqtxt`: **`Parse` now returns an error when it joins bytes that are not
  valid UTF-8 into the line break U+0085, U+2028 or U+2029.** The error wraps
  `ErrInvalidRequirementsFile`. `Parse` reads the file as bytes, so three
  steps could join the bytes `\xc2` and `\x85` into U+0085:
  - removing quotes or a backslash from a word of an option line, or of the
    options after a requirement, as in `-0\xc2""\x85`;
  - a backslash continuation, as in `-0\xc2\` and then `\x85x` on the next
    line;
  - with `WithEnv`, a `${NAME}` value and the text or value next to it, as in
    `-0${A}\x85x` with `A="\xc2"`.

  Before, these parsed, and the result held a line break. `String()` then
  wrote, for example, `-"0\u0085"`, which does not parse, because the line
  ends before the closing quote. pip decodes the file, and gets each value as
  decoded text, before it joins lines, expands values or splits words, so it
  never joins bytes. A `WithEnv` value that holds a whole line break still
  puts it in the line, as in pip.
- `reqtxt`: **U+001F (unit separator) is now whitespace when `Parse` finds
  comments and trims a line, as in pip.** pip uses Python's whitespace there,
  which also includes U+001C to U+001F. A `#` after U+001F now starts a
  comment, so `--index-url=a\x1f#b` now gives the index URL `a`. U+001F at the
  start or end of a line is now removed. `File.String()` now quotes or
  escapes a value with U+001F the same way, so that it reads back the same.
- `reqtxt`: **with `WithEnv`, `${NAME}` references are now replaced in pip's
  order.** pip finds the references of a line first, then replaces all copies
  of each one in turn, so a reference that a value adds can be expanded too.
  With `NESTED=${TOKEN}` and `TOKEN=t`, `${NESTED} ${TOKEN}` now gives `t t`.
  Before, it gave `${TOKEN} t`. A line that does not need pip's order (no
  value makes a new reference) gives the same result as before, in linear
  time. A line that needs pip's order and has more than 100 references, or
  that grows by more than 1 MiB, is now an error that wraps
  `ErrInvalidRequirementsFile`. So is a line that needs pip's order and is
  too long for it: pip's order reads the line once for each reference, and
  it may read at most 16 MiB in all. pip has no such limit, and such a line
  can make it run for a very long time.
- `reqtxt`: **with `WithEnv`, `${NAME}` expansion may now add at most 16 MiB
  to one file, in all its lines.** Over that, `Parse` returns an error that
  wraps `ErrInvalidRequirementsFile`, before it builds the expanded line.
  Before, there was no limit: a 256 KB line of `${A}` with a 4 KB value made a
  256 MB line and allocated 1.4 GB. `Flatten` now counts the 64 MiB limit on
  included files after expansion, also for each later include of a file.
- `reqtxt`: **an empty `-r` or `-c` path, such as `--requirement=`, is now an
  error.** pip fails on it too. As in pip, only the include that the line uses
  is checked, so `-r a.txt -r ''` is not an error (see the next entry).
- `reqtxt`: **an option line with `-e`, `-r` or `-c` now gives only one entry,
  as in pip.** pip reads all of the options of the line, then uses only one:
  the editable requirement of `-e`, or else the first `-r` include, or else
  the first `-c` include. pip ignores the other options of the line. Before,
  each option gave an entry. For example, `-r a.txt -i URL` gave an include
  and an index URL, and now gives only the include. `-r a.txt -r b.txt` now
  includes only `a.txt`, `-c a.txt -r b.txt` now includes only `b.txt`, and
  `--pre -e ./pkg` now gives only the editable requirement. `Flatten` opens
  only the include that the line uses. An invalid option is still an error
  anywhere on the line, as in pip.
- `reqtxt`: **on an option line, a token that does not start with `-` is now
  ignored, as pip ignores it.** Before, `--pre foo` also gave a requirement
  entry for `foo`. Options after such a token are still read, but a line
  with `-e`, `-r` or `-c` gives only one entry (see above).
- `reqtxt`: **a lone `-` is no longer an option.** pip's `optparse` reads it
  as an argument. On an option line it is now ignored, as pip ignores it, so
  `-` and `- foo` give no entries. After a requirement, it is now an
  "unexpected token" error, like any other word there, so `foo -` is now an
  error. pip ignores it there too. Before, both gave an `OptionEntry` named
  `-`.
- `reqtxt`: **a token that is only `--` now ends the options of a line, and
  the rest of the line is ignored, as in pip.** pip reads a line with Python's
  `optparse`, which reads `--` as the end of the options. Before, `--` was an
  `OptionEntry` named `--`, and the options after it were read. For example,
  `--pre -- --index-url x` gave three entries and now gives only `--pre`, and
  `foo -- --hash=sha256:x` now gives `foo` with no hash. An option that takes
  a value still takes `--` as its value, as in `--index-url --`. `--=x` is
  now an "ambiguous option" error, as in pip, because `optparse` reads `--` as
  a prefix of every long option. Before, it was an `OptionEntry` named `--`.
- `reqtxt`: **a short option with an attached value, such as `-rother.txt`,
  is now read as the option with that value, as pip reads it.** This applies
  to `-r`, `-c`, `-e`, `-i` and `-f`. Before, `-rother.txt` was an unknown
  `OptionEntry` named `-rother.txt`, so the include was lost with no error.
  Now `-rother.txt` is an include, and `Flatten` opens `other.txt`. An
  attached editable target that is not a VCS reference, URL or path, such as
  `-efoo`, is now an error, as in pip. `-r=other.txt` still reads as
  `other.txt`, but pip reads it as the path `=other.txt`.
- `reqtxt`: **a unique prefix of a long option is now read as that option,
  and a prefix of two or more options is now an error, as in pip.** pip
  reads an option line with Python's `optparse`, which accepts
  abbreviations. Before, `--index https://x` was an unknown option
  `--index`, and the index URL was lost with no error. Now it is
  `--index-url`. A prefix such as `--req` matches `--requirement` and
  `--require-hashes`, so it now fails with an "ambiguous option" error.
  Before, it was an unknown option. A full option name, such as `--pre`, is
  never read as a prefix. The older `--global-option` and `--install-option`
  options still work when written in full, but they have no prefix, because
  pip does not have them now.
- `reqtxt`: **`--pypi-url`, pip's second long name of `--index-url`, now
  gives an `OptionEntry` named `--index-url`.** `--no-require-hashes` is now
  a known option. Before, both were unknown options, and `--pypi-url`
  did not take its value.
- `reqtxt`: **after a requirement or an `-e` target, an option that takes a
  value now must have one, and it takes the next token even when that token
  starts with `-`, as in pip.** This applies to `-r`, `-c`, `-e`, `-C`, and
  the file options that take a value, such as `-i`/`--index-url`,
  `--extra-index-url`, `-f`/`--find-links`, `--no-binary`, `--only-binary`
  and `--trusted-host`. Before, these options took no value there. So
  `foo --index-url`, `foo -i`, `foo -r`, `foo -e` and `foo --no-binary` gave
  an `OptionEntry` with an empty value, and now fail with "requires a
  value". **A hash after such an option is now lost with no error:**
  `foo -i --hash=sha256:abc` gave `foo` the hash and an empty `-i`, and now
  gives `foo` no hash and gives `-i` the value `--hash=sha256:abc`. pip reads
  the line the same way, because Python's `optparse` takes the next token as
  the value of the option, whatever it starts with. The lines that this
  change makes valid are under Fixed.
- `reqtxt`: **on a line that is not a URL, only the text before the first
  `;` now decides whether the line is a local path, as in pip.** pip removes
  the marker at the first `;`, also when no whitespace comes before it.
  `foo.tar.gz;os_name=="x"` and `./pkg;os_name=="x"` are now errors, because
  an archive or a path cannot have a marker. Before, the archive was a
  requirement named `foo.tar.gz`, and the path kept the marker in its `Raw`
  text. `foo;os_name=="a/b"` is now a requirement `foo` with a marker. Before,
  the `/` in the marker made it a local path. A URL is not changed:
  `https://example.com/a.whl;os_name=="x"` is still one URL, as in pip.
- `reqtxt`: **a line is now an archive when its whole text before the marker
  ends with an archive extension, after non-empty extras at its end are
  removed, as in pip.** Before, only the first token counted. Now:
  - `foo.whl[x]` and `foo.zip[x,y]` are archives (`UnnamedEntry`). Before,
    they were requirements named `foo.whl` and `foo.zip`.
  - `foo ===x.whl` is now an error, because an archive cannot have other
    text. Before, it was a requirement. Write the version in parentheses,
    as in `foo (===x.whl )`.
  - `foo.whl [x]`, `foo.whl >=1` and `foo.whl[]` are requirements named
    `foo.whl`. Before, the first two were errors.

  A line whose first token contains `/` is still a local path.
- `reqtxt`: **the archive extensions are now pip's, and pip's rule finds the
  extension.** `.tbz`, `.tar.xz`, `.txz`, `.tlz`, `.tar.lz` and `.tar.lzma`
  are now archive extensions, so `foo-1.0.tar.xz` is now an archive. Before,
  it was a requirement. The extension now starts at the last `.`, with a
  `.tar` before it added, as in pip's `splitext`. So `foo.tar.zip` (extension
  `.tar.zip`) and `.zip` (no extension) are no longer archives. Before, any
  text that ended with `.zip` was one. This also applies to `-e` targets.
- `tags`, `wheelname`: **a tag that expands to more than 10,000 tags is now
  an error** that wraps `tags.ErrInvalidTag`. Before, a 1.2 KB tag expanded
  to 8 million tags.
- `wheelname`: **a filename with an empty project name, such as
  `-1.0-py3-none-any.whl`, is now an error** that wraps
  `ErrInvalidWheelFilename`.
- `wheelname`: **`Parse` and `ParseTags` now check the project name as
  packaging's `parse_wheel_filename` does.** It may have only Unicode letters
  and numbers, `_` and `.`, and no `__`, because PEP 427 escapes each run of
  other characters to one `_`. A name with any other character, such as a
  space, `+`, `~`, a control character or U+00A0, is now an error that wraps
  `ErrInvalidWheelFilename`. So are `foo__bar` and a name that is not valid
  UTF-8. Before, any non-empty name was accepted.
- `distribution`: **parsing a wheel or sdist now fails when a METADATA or
  PKG-INFO candidate is over 64 MiB uncompressed.** Before, the whole entry
  was read into memory, so a small archive that decompresses to many GB could
  use all memory.
- `version`, `requirement`, `reqtxt`: **a number in a version with more than
  4,300 digits is now an error,** the same default limit as Python's `int()`,
  so packaging on Python 3.11 and later rejects it too. This covers the
  release, epoch, pre, post and dev numbers and all-digit local segments.
  Before, `math/big` used quadratic memory: a 400,000-digit number allocated
  350 MB.
- `version`: **`Specifiers.And` now returns an error that wraps the new
  `ErrTooManyOrGroups` when both sets have more than one OR group and the
  result would have more than 10,000.** `And` makes one group for each pair
  of groups, so two sets of 1,200 groups made 1.4 million groups and
  allocated 3.4 GB. A set with one group, or an empty set, does not make the
  count grow, so `And` with it has no limit, even for a set of more than
  10,000 groups.
- `version`: **`Specifiers.And` now returns an error that wraps the new
  `ErrTooManySpecifiers` when the result would have more than 100,000
  specifiers and more specifiers than the two sets together.** `And` copies
  all the specifiers of both groups into each result group. The OR group
  limit does not see the size of each group, and a set with one group has no
  OR group limit. So 2 groups of 2,000 specifiers and 5,000 groups of 1 made
  20 million specifiers and allocated about 20 GB. `And` of two sets with one
  group each, or with an empty set, makes no more specifiers than the two
  sets together, so it never returns this error.
- `distribution`: **a GPG signature file over 1 MiB is now an error** that
  wraps `ErrTooLarge`. Before, the whole file was read into memory. A
  signature is about 1 KB.
- `version`: **a `===` value now ends at any Python whitespace, as in
  packaging.** Before, it ended only at Go's whitespace, so `===x\vy` was the
  value `x\vy`. It is now an error.
- `requirement`, `reqtxt`: **after a version in a requirement, only space and
  tab are allowed, as in packaging.** Before, `foo>=1.0` followed by `\v`,
  U+00A0, U+2028 or other Unicode whitespace parsed as `foo>=1.0`. It is now
  an error.
- `requirement`, `reqtxt`: **`||` in a version specifier is now an error,
  except in the value of `===`, as in packaging.** `||` is an OR in package
  `version`, but it is not PEP 508. Before, `Parse` accepted some such
  requirements, such as `foo>1.0||*`, and `String()` could write one that did
  not parse back, such as `foo>1.0||>=0.0.0`. A `===` value can now contain
  `||`: `foo===a||b` is one `===` specifier with the value `a||b`. Before, it
  was an error. `version.NewSpecifiers` still reads `||` as an OR.
- `marker`: **in a version comparison, `Evaluate` now lets the specifier
  decide when the value is not a version, as packaging does.** When the
  operator and the literal form a valid specifier, a value that is not a
  version matches nothing, and `===` compares the value as written, ignoring
  case. Before, such a value fell back to the string operators, so
  `python_version != "3.11"` was true for the value `garbage`, and
  `===` compared the normalized version, so
  `python_full_version === "3.11.4"` matched `3.11.04`. Each is now as in
  packaging 26.2 and 26.3. This matters for a target that
  `EnvironmentFromTarget` builds, whose `platform_release` is empty:
  `platform_release != "5.0"` was true and is now false. `EvaluateUndecidable`
  still reports the empty variable, so a caller that must keep the edge can.
- `marker`: **`Evaluate` now reads a comma or `||` in the literal of a
  version comparison as packaging does.** It builds one specifier from the
  operator and the literal, as packaging's `Specifier(f"{op}{rhs}")` does.
  Before, it built a specifier set, which read `python_version >= "3.8,<4"`
  as two constraints. Now the specifier is invalid, and the comparison falls
  back to the string operators, as in packaging 26.2 and 26.3. Most such
  markers stop matching: `python_version >= "3.8,<4"` was true and is now
  false. A `!=` marker can start to match: `python_version != "3.8,!=3.11"`
  was false for Python 3.11 and is now true.

### Added

- `distribution`: when `Parse` cannot read a wheel or sdist, its error now
  wraps the cause, so `errors.Is` and `errors.As` can match it (for example
  `zip.ErrChecksum` for a corrupt wheel). The message text does not change.
- `distribution`: new `ErrTooLarge` and `ErrUnknownArchiveFormat`, which the
  error from `Parse` wraps when an archive entry is over 64 MiB, when a GPG
  signature file is over 1 MiB, or when a file is not a zip or a gzipped tar
  archive. Match them with `errors.Is`. Before, the unknown-format error was
  in an internal package, so other modules could not match it. Its message
  text does not change.

### Fixed

- `marker`: **`String()` now writes every literal so that it parses again.**
  A backslash is written as `\\`. A value with both quote characters is
  written with each `"` as `\x22`. A line break is written as an escape, such
  as `\n`. Other characters, such as `#` and `-`, are written unchanged.
  Before, `os_name == "C:\\U"` was written as `os_name == "C:\U"`, which does
  not parse.
- `marker`, `requirement`, `reqtxt`: **`String()` now writes a byte in a
  marker literal that is not valid UTF-8 unchanged,** so the literal parses
  back to the same value. Before, each such byte was written as U+FFFD, so
  `os_name == "a\xffb"` (with the raw byte `0xFF`) parsed back with a
  different value.
- `requirement`: **`String()` now writes an extra that normalizes to a
  trailing `-` with a trailing `_`,** so `foo[a_]` parses again. `Extras`
  still holds the normalized `a-`. Before, `String()` wrote `foo[a-]`, which
  does not parse.
- `requirement`: **`String()` now writes a URL that starts with `#` or `-`
  directly after `@`,** as in `foo @#frag`, so a requirements file does not
  read it as a comment or as options.
- `reqtxt`: **`File.String()` now writes every value so that it parses back
  to the same value.** Include paths and `-e` targets are quoted when they
  have whitespace, quotes or a backslash. A `#` after whitespace in a quoted
  value is written as `"\#"`. A `#` or `-` after whitespace in a marker
  literal is written as `\x23` or `\x2d`, because pip reads ` #` as a comment
  and ` -` as the start of the options, also inside quotes. `marker.String()`
  and `requirement.String()` do not write these escapes, so their output stays
  readable by tools that do not decode escapes, such as `packaging` before
  22.0. pip decodes these escapes only from pip 24.1, the first release that
  bundles `packaging` 22.0 or later. Older pip reads `\x23` as four
  characters, but it cannot read a ` #` or ` -` in a literal at all. In an
  option name, the part after the `-` is quoted, as in `-" 0"`. Before,
  `-r a\ b.txt` was written as `-r a b.txt`, which reads as two entries.
- `reqtxt`: **`Parse` and `File.String()` now keep a byte that is not valid
  UTF-8 in an option value, an include path, or an `-e` target.** Before,
  `Parse` changed each such byte to U+FFFD when it split an option line, and
  `String()` did the same when it quoted a value. So
  `--index-url="a \xffb"` (with the raw byte `0xFF`) read back with a
  different value.
- `reqtxt`: **`File.String()` now writes an option named `-` with no value as
  `-=""`.** `Parse` gives this option for the token `-=`. Before, `String()`
  wrote a bare `-`, which reads back as no entry, or as an "unexpected
  token" error after a requirement.
- `reqtxt`: **`File.String()` now writes a requirement that would read back
  as a local path in a form that reads back as the same requirement,** in
  `Parse` and in pip 21.2.4:
  - A version with `/`, such as `0===a/b`, gets a space before it:
    `0 ===a/b`. Before, it read back as a local path, and
    `0 ===a/b ; os_name == "x"` did not parse again.
  - A version with an archive extension, such as `===x.whl` or
    `==1.0+a.zip`, is written in parentheses with a space before `)`:
    `foo (===x.whl )`. pip 21.2.4 reads a `)` just after a `===` version as
    part of the version.
  - A project name with an archive extension and no version gets empty
    extras, `foo.whl[]`, or a space before its extras, `foo.whl [x]`. pip
    reads `foo.whl` and `foo.whl[x]` as files. Before, `foo.whl` read back as
    a local path, and `foo.tar.gz; python_version > "3"` did not parse again.
- `reqtxt`: **`-C`, pip's short form of `--config-settings`, is now read as
  `--config-settings`.** `foo -C x=y` and `foo -Cx=y` now give `foo` the
  option `--config-settings` with the value `x=y`. Before, `-C` was an
  unknown option, so `foo -C x=y` failed with "unexpected token". `-C=x=y`
  gives the value `x=y`, but pip reads it as `=x=y`.
- `reqtxt`: **after a requirement or an `-e` target, an option that takes a
  value now takes the next token as its value, as in pip.** This includes
  the file options, such as `--index-url`, and `-r`, `-c` and `-e`. So
  `foo --index-url https://x` now gives `foo` the option `--index-url` with
  the value `https://x`, the same as `foo --index-url=https://x`. And
  `-e ./a -e ./b` now gives the editable requirement `./a` with the option
  `-e` and the value `./b`. pip ignores these options on a requirement line,
  but this package keeps them. A value attached to a short option, as in
  `foo -rother.txt`, is now read as on an option line. Before, these options
  took no value there, so a line with a value after one of them, such as
  `foo --index-url https://x`, failed with "unexpected token", and
  `foo -rother.txt` gave an unknown option named `-rother.txt`. An option
  with no value, or one before another option, now reads differently (see
  Breaking).
- `reqtxt`: **a line such as `foo.zip @ https://example.com/foo.zip` is now a
  named URL requirement, as in pip.** When a line looks like an archive but
  the text before `@` does not look like a path, pip reads it as
  `name @ url`. Before, it was an error. An `@` in the marker does not count,
  because pip removes the marker first, so `foo.tar.gz ; os_name == "a@b"`
  is still an error.
- `reqtxt`: **whitespace in a requirement line is now kept as written,** as
  pip keeps it. Before, a tab or two spaces inside a quoted marker literal or
  a quoted option value became one space.
- `reqtxt`: **with `WithEnv`, whitespace that a value adds at the start or end
  of a requirement line is now removed,** as pip removes it. The line is
  trimmed before the expansion, so with `A=" ./pkg"`, the line `${A}` was an
  `UnnamedEntry` with the `Raw` text ` ./pkg`, which did not read back the
  same after `File.String()`. Now `Raw` is `./pkg`.
- `wheelname`: **`CompareBuildTags` now compares build numbers of any size.**
  Before, numbers too large for `int` compared wrongly.
- `marker`, `requirement`, `reqtxt`: **syntax error text for a long input is
  now short.** When the input is longer than 1024 bytes, the error shows only
  80 bytes on each side of the error, with `...` where text is cut, and marks
  at most 80 bytes of the error span. Before, the error included the whole
  input, so a 2 MB input made an error of more than 2 MB.
- `version`, `requirement`, `reqtxt`, `distribution`: **errors that show
  input text now show at most 200 bytes of it,** then `...` and the full
  length in bytes. Shorter text is shown as before. This applies to
  `version.Parse`, `NewSpecifier` and `NewSpecifiers` errors, the version
  specifier error from `requirement.Parse`, and the `reqtxt` errors for
  editable targets, direct references, unexpected tokens, `--hash` values, and
  `Flatten` include paths. Before, a 2 MB version specifier made an error of
  about 4 MB. In `distribution.Parse` errors, the name of an archive entry and
  a `Metadata-Version` value are now also quoted, as with `%q`, so a line break
  or an escape sequence in them is not written as it is. Before, a 64 KB sdist
  with a 500 KB entry name made an error of 1 MB. The error for a malformed
  header line in a METADATA or PKG-INFO file now also shows at most 200 bytes,
  and `errors.Unwrap` still gives the error of `net/mail`. Before, a 500 KB
  line made an error of 500 KB.
- `version`: **the error for an operand that a `NewSpecifiersWithSanitizer`
  sanitizer makes invalid no longer has empty parentheses.** It was
  `version parse error (): malformed version: X` and is now
  `version parse error: malformed version: X`.
- `distribution`: `Parse` no longer panics on a `.tar.gz` file that is empty
  or is not gzip. It now returns an error.
- `version`: **`Parse`, `NewSpecifier` and `NewSpecifiers` now allow all of
  Python's whitespace where packaging allows whitespace:** around a version,
  around a specifier, between an operator and its version, and around each
  comma-separated part. packaging's patterns run on a Python str, where `\s`
  also matches U+001C to U+001F and Unicode whitespace such as U+00A0 (no-break
  space) and U+3000. Before, only `[\t\n\v\f\r ]` was allowed, so `1.0`
  followed by U+00A0 was an error. Whitespace inside a version is still an
  error.
- `requirement`, `reqtxt`: **U+001C to U+001F between an operator and its
  version are now allowed, as in packaging,** like the other whitespace
  there. For example, `foo>=\x1f1.0` is now `foo>=1.0`. Before, it was an
  error.

### Notes

- `version`, `marker`: **checking a version against a specifier, and
  `Marker.Evaluate`, allocate much less.** A `Specifier` now keeps its
  operand parsed, so `Check` does not parse it on each call, and a parsed
  version no longer builds comparison-key parts that it then discards.
  `Specifiers.Check` is about 75% faster, `version.Parse` about 10% faster,
  and `python_version >= "3.8"` evaluates with 36 allocations instead of 108.
  A marker with no version or `extra` comparison evaluates with none. The
  cost is memory: a parsed `Specifier` now holds about 650 bytes, not 72.
- `distribution`: **a `.tar.gz` sdist is now read in one pass.** Before,
  `Parse` decompressed it once to list the entries and again for each
  PKG-INFO candidate. It picks the same PKG-INFO, with two exceptions that
  were not predictable before: among candidates of the same depth, archive
  order now always decides (before, with more than 12 candidates, the order
  could change), and when two tar entries have the same name, each one is
  now read (before, the first one was read for both). The pass reads a
  candidate only if it can replace the one found so far, and at most 1 MiB
  of candidates in all. The candidates that this limit leaves unread, and
  that can be the result, are read in one second pass, so an sdist with a
  PKG-INFO over 1 MiB takes two passes, never more (before, one more for
  each candidate).
- `reqtxt`: **`Flatten` now calls `open` and parses each file only once,**
  also when the file is included more than once. Each include still gives
  its own copy of the entries, and the limits still count each include.
- `reqtxt`: **`File.String()` cannot write three kinds of value, and its
  output then does not read back as the same file.** `Parse` gives each
  kind only with `WithEnv`, when an environment variable's value adds the
  text, as in pip:
  - A value that holds a line break. A requirements file has no escape for a
    line break, so a quoted value no longer parses, and a URL reads back as
    two lines. Marker literals are not affected.
  - A target (not `-e`) that starts with `-`, or has a `#` at its start or
    after whitespace. pip reads a target with no quotes or escapes, so
    `#/` reads back as a comment, and `-/` as an option.
  - The URL of a requirement, when it has a `#` after whitespace other than a
    space or a tab, such as U+00A0. pip reads a URL with no quotes or
    escapes, so `https://h/a #b` reads back as `https://h/a`. A URL
    from `requirement.Parse` with a `-` after such whitespace also does not
    read back: the rest of the URL becomes an option.

## [0.13.0] - 2026-10-19

### Breaking

- The module now requires **Go 1.27.2** (was 1.25). Consumers on an older Go
  toolchain must upgrade, and `go mod tidy` will raise their own `go` directive
  to at least 1.27.2.
- `marker`, `requirement`, `reqtxt`: **non-ASCII `extra` marker literals now
  normalize like Python's `str.lower()`** (see the `extras` entry under
  `Fixed`). This changes `String()` output and `Evaluate` results:
  `extra == "Ä"` now renders as `extra == "ä"`. `extra == "ΑΣ.Β"` no longer
  matches the active extra `ΑΣ_Β` (`ασ-β` vs `ας-β`). Invalid UTF-8 bytes no
  longer collapse to U+FFFD, so `"\xff"` no longer matches `"\xfe"`. (#25)

### Added

- `packagename`: new package with `Normalize`, the PEP 503 entry point for
  project-name normalization. It returns exactly what `extras.Normalize`
  returns; both now delegate to one shared internal implementation. (#25)

### Fixed

- `extras`: `Normalize` now lowercases non-ASCII letters the way Python's
  `str.lower()` does, matching pypa/packaging's `canonicalize_name`: `Ä`
  becomes `ä`, `İ` becomes `i` plus U+0307, and `Σ` becomes `ς` at the end
  of a word. Previously only ASCII letters were lowercased. Bytes that are not
  valid UTF-8 now pass through unchanged; previously each was replaced with
  U+FFFD. Valid PEP 508 names are ASCII, so their results do not change. (#25)

## [0.12.0] - 2026-10-09

### Added

- `distribution`: Metadata 2.5 (PEP 794) and 2.6 (PEP 808) are now recognized.
  Metadata 2.5 adds `Import-Name` and `Import-Namespace` fields; 2.6 has no new
  fields (behavior change for `Dynamic` only).

### Fixed

- `distribution`: `License-File` is now parsed as a multi-value field, matching
  the PEP 639 spec. Previously it was incorrectly treated as single-value.

## [0.11.0] - 2026-09-25

### Breaking

- `marker`, `requirement`, `reqtxt`: **marker string literals now decode Python
  escape sequences, and malformed escapes are rejected.** `"line\nbreak"` compares
  as a real newline, not a backslash and `n`, matching `pypa/packaging`. A truncated
  `\u`/`\U`, a `\U` above U+10FFFF, or an octal `\8`/`\9` is now a parse error
  where it used to be accepted. (#58, rstudio/package-manager#19401)

### Added

- `version`: `UpstreamPackagingSHA` names the one pypa/packaging commit that every
  ported-code citation in this module is pinned to. (#60)

### Fixed

- `requirement`: in `name @ url`, the URL now ends at a space or tab only, matching
  `pypa/packaging`. A bare trailing line break is kept in the URL rather than
  handled by a special case. (#59, rstudio/package-manager#19402)
- `distribution`: `NewArchiveReader` no longer leaks an open file when a
  `.tar.gz` holds no readable tar header.

### Notes

- `NOTICE`: uv-pep508 is credited as Apache-2.0 OR BSD-2-Clause (Copyright (c) 2023
  konstin), not Apache-2.0 OR MIT, and the Aqua Security copyright for `version/`
  is now included. Source files now carry provenance headers. There is no code
  change. (#60, rstudio/package-manager#19394, rstudio/package-manager#19395)

## [0.10.0] - 2026-09-18

### Added

- `wheelname`: **`ParseTags` reads a wheel's compatibility tags without requiring
  its version to parse**, returning a `WheelTags` of name, build tag and tags.

  `Parse` rejects the whole filename when only the version segment fails PEP 440,
  and the version contributes nothing to a PEP 425 tag. PEP 427 escapes runs of
  non-alphanumeric characters to `_`, so a legal local version like `1.0+cpu`
  reaches disk as `1.0_cpu` and does not parse. Measured over a full-corpus sweep
  of 14.3M mirrored PyPI wheels, 221 of the 299 rejected filenames failed on the
  version alone with their tags fully readable — and that silently understated
  real platform compatibility for the affected releases.

  Un-escaping inside `Parse` was considered and rejected: the escaping is not
  losslessly invertible. Both `2.5.0+post1_cpu` and `2.5.0_post1+cpu` parse from
  the escaped `2.5.0_post1_cpu` and only the second is correct, so un-escaping
  would return a plausible wrong version with no error. `Parse`'s behaviour is
  unchanged.

  ⚠️ One trade-off worth knowing: dropping version validation also drops the only
  signal that rejected some malformed names. `too-few-py3-none-any.whl` has five
  fields and `few` where a version belongs, so `ParseTags` accepts it while
  `Parse` does not. Re-validating the version to close that gap would defeat the
  function's purpose. Use `Parse` when you need the version.

## [0.9.0] - 2026-08-28

### Added

- `marker`: `Marker.EvaluateUndecidable` reports whether a marker is satisfied
  **and** which of its comparisons could not be decided, and `Marker.Variables`
  reports the environment variables a marker references.

  `Evaluate` returns a bare `bool`, so a caller cannot distinguish "false" from
  "could not tell". Two things produce the latter: `~=` and `===` reaching the
  generic string-operator table, which has no semantics for them (pypa/packaging
  raises `UndefinedComparison`), and an environment variable that resolves to
  `""`, which `EnvironmentFromTarget` legitimately does for `platform_release`
  and `platform_version`, since a *declared* target has no kernel to report.

  A consumer that must not discard a dependency edge (building a mirror or an
  offline bundle, where a dropped edge means a missing package and no fallback)
  previously had to scan `Marker.String()` for those operators and variable
  names, with false positives on quoted literals and a token list to keep in
  sync by hand.

  `Variables` covers the half this library cannot decide for the caller: a
  declared `3.13` forces the caller to invent a `PythonFullVersion`, and an
  invented value is decidable-but-arbitrary (`>= "3.13.2"` is false at `3.13.0`,
  true at `3.13.99`). Only the caller knows which fields it fabricated; it just
  needs to ask which variables a marker touches.

  Ordered comparisons on string operands are deliberately **not** undecidable:
  `<`/`>` returning false and `<=`/`>=` collapsing to equality is faithful to
  packaging, whose operator table is the same. Verified against 26.3.

  `Evaluate` is now a wrapper and its behaviour is unchanged.

- `tags`: `Matcher.IsCompatibleOrNewer` additionally accepts a same-family,
  same-architecture platform tag whose version is **above** the declared one.

  The platform walks run downward from the declared version to a floor, so a
  `Matcher` answers "can the host I described run this wheel". A mirror or an
  offline bundle asks whether a *durable declaration* of that host should collect
  the wheel, and the two diverge over time: a set compiled once quietly stops
  matching wheels built for platforms released since. Accepting a too-new
  platform costs bytes; rejecting one costs availability, and for an air-gapped
  mirror a wheel not collected cannot be obtained at all.

  The interpreter and ABI axes are not relaxed, so a `cp314` wheel is still
  rejected by a `cp313` target however new its platform tag, and a free-threaded
  target does not gain `abi3` wheels. No rank is reported, deliberately: these
  tags fall outside the ordered set the `Matcher` generated.

- `tags`: `Target.CompileAnyLibc` compiles a linux target for both libc families
  and returns one `Matcher` accepting either, glibc ranked ahead of musl.

  `Compile` requires a `Libc`, and platform tags are manylinux **xor** musllinux
  depending on it, so "linux x86_64, either libc" previously meant compiling two
  targets and unioning them by hand. Omitting the musl one is silent: every
  `musllinux` wheel stops matching with nothing to say a whole family was dropped.

- `tags`: `Archs(os)` and `OSes()` expose the architecture lists `Compile`
  validates against, as copies.

  Previously package-private, so a caller validating an operator-supplied
  `os/arch` string could reject a value but not report what it would have
  accepted. The spellings are neither uniform nor guessable: windows uses
  `amd64` where linux uses `x86_64`, and macOS uses `arm64` where linux uses
  `aarch64`.

- `reqtxt`: every `Entry` and `OptionEntry` carries a `Source` with the file and
  line it came from, plus `SourceOf` and a `WithPath` parse option.

  `Flatten` splices every include level into one flat `File` and consumes each
  `IncludeEntry`, so afterwards nothing remained to attribute an entry to a file,
  and no entry carried a line number at all. That matters most for whole-file
  options, since `Pre()` and `IndexURL()` are any-wins across the flattened
  result: a single `--pre` nested three includes deep, even inside a `-c`
  subtree, silently changes what a caller collects. "Enabled by line 2 of
  extra.txt" is a materially better diagnostic than "enabled", and on a machine
  with no network it is the difference between diagnosable and not.

  `Flatten` sets the path per included file automatically. `Parse` leaves it
  empty unless `WithPath` is given, since it takes content rather than a
  filename.

### Fixed

- `reqtxt`: `--all-releases`, `--only-final` and `--use-feature` are recognized.
  All three are in pip's `SUPPORTED_OPTIONS`, and the consequence of their
  absence was worse than losing normalization: an unrecognized option is assumed
  boolean, so its argument was dispatched as its own line and became a
  **fabricated requirement**. `--use-feature 2020-resolver` produced a package
  named `2020-resolver` from a valid pip file.

  `--all-releases` and `--only-final` are pip's per-package replacements for
  `--pre`, which pip refuses to combine with them.

- `reqtxt`: a standalone `--hash` line is no longer an error. pip logs *"line %s
  has --hash but no requirement, and will be ignored"* and continues, so the file
  installs fine and rejecting it made this package stricter than pip. It is
  surfaced as a file-level option rather than dropped, so a caller can reproduce
  pip's warning.

- `reqtxt`: `Flatten` with a nil `open` callback returns an error instead of
  panicking.

- `tags`: `riscv64` and `loongarch64` targets now claim the same manylinux
  series as every other non-x86 architecture — floored at glibc 2.17, with the
  `manylinux2014_<arch>` legacy alias — matching pypa/packaging.

  These two architectures were inherited from uv's floor table, which floors
  them at glibc 2.31 and 2.36 respectively and records no legacy alias for
  either. Because a target below its floor claims no manylinux tag **at all**
  rather than a shortened list, the effect was not marginal: a `loongarch64`
  host on glibc 2.35 (Loongnix, Debian — a real configuration) was offered 42
  tags where packaging 26.2 computes 582, so no manylinux wheel whatsoever.
  `riscv64` on glibc 2.28 gave 42 against 393. Both figures now match packaging
  exactly.

  Both causes had to be fixed together: raising the floor alone leaves the alias
  missing, because packaging's legacy map is keyed by glibc version *alone* and
  is therefore architecture-independent.

  Callers that compile a target for either architecture will now accept
  manylinux wheels they previously rejected. That is the point — this package
  answers "is this wheel installable on the declared target", and being narrower
  than pip means rejecting wheels pip would install. For a mirror or an offline
  bundle that shows up as silently omitted content the client cannot then
  obtain.

  `TestLinux_NarrowNonX86Floors`, which pinned the old narrow output, is
  replaced by `TestLinux_NonX86FloorsAreUniform`, a parity assertion against
  `aarch64` that holds as the manylinux series grows.

## [0.8.0] - 2026-08-19

### Breaking

- `license`: `Types` takes a third argument, the raw free-form `License` field.
  Callers that pass only the expression and the classifiers must add it; pass
  `""` to keep the previous behaviour exactly.

### Added

- `license`: `Types` now derives a license from the legacy free-form `License`
  field when neither `License-Expression` nor a `License ::` classifier says
  anything. This is the population that previously derived to `Unknown`.

  The tier is deliberately strict: **one unrecognized token rejects the whole
  field.** The field resolves only when it is itself a published, non-deprecated
  SPDX identifier, or an SPDX expression whose every identifier is one. That is
  what stops an unrecognized token from producing a license — `3-Clause BSD
  License` tokenizes to `3-Clause` / `BSD` / `License`, and accepting the
  plausible part would attribute `BSD-3-Clause` to a package on the strength of
  a word. It is not a guarantee that a recognized token was *meant* as an
  identifier: SPDX publishes around 120 single-word identifiers, some of them
  ordinary words or company names, so a package whose `License` field reads
  `Intel` resolves to the Intel Open Source License.

  The tier is also suppressed entirely when the package carries any
  `License ::` classifier, including one SPDX has no identifier for. Such a
  classifier still says something — `License :: Other/Proprietary License` is a
  positive statement — and it would otherwise reach this tier looking identical
  to a package that declared nothing, letting a stray free-form `MIT` overrule
  it.

  The rule settles the ambiguous spellings without anyone adjudicating them.
  Bare `GPL` and `GPLv3` are not identifiers, so they are rejected rather than
  resolved to a guessed version; bare `BSD` names a family with several
  incompatible members; aliases in real use such as `Apache 2.0` and
  `MIT License` are rejected for the same reason, and recognizing them is a
  separate decision requiring per-entry review. Matching is case-insensitive,
  so `mit` resolves to `MIT`.

  Because it runs last, the tier can only move a package **out** of `Unknown`,
  never overrule a license the package declared through a structured field.

  Measured against the live PyPI corpus (1,745,000 free-form-only
  (name, version) pairs, 17,846 distinct strings, captured 2026-08-18):
  **48.35% resolve**, from 278 distinct strings. The largest remaining
  rejections are `UNKNOWN` (69,824), `Apache 2.0` (63,176),
  `Apache License 2.0` (57,107), `BSD` (44,585) and `MIT License` (40,663).

- `license`: the free-form tier checks identifiers against the published SPDX
  License List (`license/data/spdx_licenses.json`, generated by
  `license/data/gen_spdx_licenses.py`). Deprecated identifiers are excluded, so
  a free-form `GPL-3.0` or `AGPL-3.0` does not resolve — both are ambiguous
  between the `-only` and `-or-later` forms that replaced them.

  ⚠️ This check is scoped to the free-form tier. `License-Expression` is still
  passed through without validation, so the same string resolves there. Making
  the two agree is a larger behavior change and is deliberately not in this
  release.

## [0.7.0] - 2026-08-14

### Added

- `version`: `Version.ReleaseKey()` and the `ReleaseKey` type, for consumers
  that need to order or partition versions by their **release** — the epoch and
  the release segments with trailing zeros stripped — ignoring the
  pre/post/dev/local suffix. `ReleaseKey.Compare` orders two keys, and
  `ReleaseKey.String` renders a key in canonical shortest form.

  Until now the only way to reach a version's release from outside this
  package was `BaseVersion()`, which renders the version back to text (a
  `bytes.Buffer` plus one `math/big` decimal conversion per segment) and
  leaves the caller to split the result apart again. `ReleaseKey` derives the
  same answer from the parsed fields: **~16 ns and zero allocations, against
  ~220 ns and 10 allocations** for the render-and-split it replaces, measured
  on `2024.10.31`. Comparing two packed keys is ~3 ns; ~8 ns when either side
  did not pack.

  ⚠️ The ~16 ns is for a `Version` held in a local. The receiver is by value
  and the method does not inline, so a caller ranging over a `[]Version` pays
  the struct copy too — about 24 ns.

  The ordering is exact at every magnitude — PEP 440 puts no ceiling on an
  epoch or a release segment, and datestamped and calendar versions push real
  segments high — so keys that do not fit the packed layout compare as
  arbitrary-precision integers. It is pinned to pypa/packaging 26.2's own
  release key (`Version._key[0:2]`) by a frozen fixture.

  ⚠️ `ReleaseKey` is deliberately coarser than the version order: `1.0`,
  `1.0.0`, `1.00`, `1.0a1`, `1.0.post3.dev2` and `1.0+ubuntu1` all share one
  key. It is also coarser at the zero value — the zero `ReleaseKey` compares
  equal to the key of `"0"`, where `Version.Compare` sorts an uninitialized
  `Version` strictly below every real version.

  ⚠️ **`ReleaseKey.String()` is not a bound on the group.** It renders the
  shortest version string carrying the key, not the smallest version carrying
  it: `1.0a1` and `1.0.dev0` carry the key of `"1"` and sort strictly *below*
  `Parse("1")`, and `.postN` and `+local` sort above it without limit. And
  because a `ReleaseKey` holds a slice it is not comparable with `==` and
  cannot be a map key — sort by `Compare` and scan the equal runs.

## [0.6.0] - 2026-08-14

### Notes

- `version`: `Compare` (and everything built on it: `Equal`, `LessThan`,
  `SortedVersions`, specifier evaluation) is dramatically faster for typical
  versions. A fixed-size integer comparison key is computed once at `Parse`
  time; when both versions carry one, comparison is a handful of integer
  compares with zero allocations (~15 ns vs ~2.3–2.9 µs and 25–28 allocations
  per call before). Versions that do not fit the packed layout — nonzero
  epoch, a local label, more than 6 release segments after trailing-zero
  stripping, a release segment ≥ 2^32, or an unusually large pre/post/dev
  number — fall back to the general path, whose ordering is unchanged.
  Against the production PyPI index (7,666,849 version occurrences), 97.26%
  of versions pack.

  Packing was chosen over the two cheaper remedies after measuring all
  three independently on the same benchmark: removing the
  `reflect.DeepEqual` pre-check inside go-version's `Parts.Compare` is
  worth 1.39–2.05x warm on its own, removing this package's
  `String() == String()` fast path 1.18–1.51x, and both together
  1.70–3.45x — while the packed key alone reaches 2.1–5.2x and, measured
  combined with the `DeepEqual` removal, gains nothing further, because
  packable pairs never reach `Parts.Compare` at all. The `DeepEqual`
  removal therefore stays out of this module (it belongs to
  rstudio/go-version); the fast-path removal ships here (next entry).

  One cost is scoped to unpackable versions (in practice:
  local-labeled ones, which PyPI itself rejects on upload but private
  indexes may carry): comparing an EQUAL pair of them is somewhat slower
  than before, because the general path no longer short-circuits equality
  by rendering both sides to strings (see the next entry) and now pads
  release segments into a fresh slice (see Fixed below). Measured end to end on go-pyresolver's resolver
  benchmark: 2.1–5.2x faster warm resolutions, 3.1–11.8x cold.

  Ordering is pinned to the reference implementation in CI: fixtures ranked
  by pypa/packaging 26.2 — a 338,688-version generated grid crossing every
  packed-field limit, plus 10,064 unique versions sampled from the
  production PyPI index — must agree with `Compare` exactly, on top of the
  existing PEP 440 conformance tables.

- `version`: `Compare` no longer renders both versions to strings as an
  equality fast path. With the packed key in place that check could only
  serve pairs where at least one side is unpackable, and the key comparison
  answers those without the two allocations. Measured alone it was worth
  1.18–1.51x warm on the resolver benchmark; with the packed key it is
  subsumed.

### Fixed

- `version`: comparing by-value copies of one `Version` from two goroutines
  was a data race. go-version's `Parts.Normalize` leaves spare capacity on
  the comparison key's release slice and `Parts.Padding` appended into it in
  place, so copies shared — and wrote to — one backing array. `Compare` now
  pads into a fresh slice, making it read-only on both receivers: a parsed
  `Version` is now safe to share across goroutines. (The underlying
  `rstudio/go-version` behaviour is unchanged; this fix sidesteps it.)

## [0.5.0] - 2026-08-10

### Fixed

- `tags`: pre-3.8 CPython targets got the wrong exact ABI, so they matched no
  real extension wheel. The ABI carries abiflags — pymalloc `m` below Python 3.8,
  UCS-4 `u` below 3.3 — which were not emitted, so a CPython 3.7 target claimed
  `cp37-cp37-<platform>` where the correct tag, and the one **every** real
  CPython 3.7 extension wheel on PyPI carries, is `cp37-cp37m-<platform>`.

  This is the reachable, real-world case of the same failure the entries below
  describe: a matcher built for a 3.7 client declined every non-`abi3` binary
  wheel and silently fell back to an sdist. Affected: all of 2.x, and 3.0–3.7
  (`cp27mu`, `cp32mu`, `cp35m`, `cp36m`, `cp37m`, …). 3.8 and later were already
  correct. Now pinned by fixtures generated from `packaging` 26.2 for cp27, cp32
  and cp37.

  ⚠️ One part of this is only right for Linux targets, and is documented in the
  package docs rather than silently fixed. `packaging` derives the UCS-4 flag
  from the *running* interpreter rather than the requested version, so it answers
  `u` for any declared 2.x target; UCS-4 was the Unix default while Windows and
  macOS CPython 2.x were UCS-2, which is the `cp27mu` vs `cp27m` split visible on
  PyPI. This release reproduces `packaging`'s answer, so a Windows or macOS 2.x
  target names an ABI no real wheel carries. Doing better means deliberately
  diverging from the reference.

- `tags`: three `(major, minor)` version floors were written as
  `major == floor.major && minor >= floor.minor`, which is a same-major test
  rather than a version comparison — it answers "below the floor" for every input
  whose major differs, *including* inputs above it. All three now go through one
  lexicographic helper.

  **No currently constructible tag or interpreter reaches any of them**, and the
  fix is not claimed to change a real-world answer. glibc's major has been 2
  since 1997, every musl release is 1.x, and there is no Python 4, so each case
  needs a version that does not exist:

  - `BaselinesFor` returned *no* glibc baselines for a lower-major floor such as
    `manylinux_1_0_x86_64`, when every recorded glibc 2.x satisfies `>= 1.0`.
  - A musl target with a major other than 1 got no `musllinux` tags at all.
    Upstream's `_musllinux.platform_tags` uses the major it is given verbatim, so
    a musl 2.3 target now yields `musllinux_2_3` down to `musllinux_2_0`.
  - A Python 4.0 target got no `abi3` tier, where upstream's `_abi3_applies`
    compares tuples (`>= (3, 2)`) and does emit `cp40-abi3-<platform>`.

  They are fixed because a floor that is not a comparison is wrong on its face,
  and this is the kind of latent defect that becomes reachable the moment a tag
  is built from parsed input rather than a fixed list. Both hypothetical cases
  are pinned by golden fixtures generated from `pypa/packaging` 26.2 rather than
  hand-written, so the expected output is measured even though no such platform
  exists yet.

- `tags`: a glibc target now claims the glibc major versions *below* its own, as
  `pypa/packaging` does. glibc guarantees compatibility across major versions
  ("we can assume compatibility across glibc major versions",
  [sourceware #24636](https://sourceware.org/bugzilla/show_bug.cgi?id=24636)), so
  a glibc 3.5 target yields `manylinux_3_5`…`manylinux_3_0` and then
  `manylinux_2_50`…`manylinux_2_5`, legacy aliases included. Previously it
  yielded no `manylinux` tags at all.

  **No real target changes.** glibc's major has been 2 since 1997, and the
  older-major walk cannot fire for a major-2 target — every glibc 2.x golden
  fixture is byte-identical. The behavior is pinned in both directions: unchanged
  for 2.x, and recorded for 3.5 on x86_64 and aarch64 by fixtures generated from
  `packaging` 26.2.

  Enumerating an unreleased major requires knowing where its minors stop, which
  upstream takes from `_LAST_GLIBC_MINOR` — a `defaultdict` returning 50 that its
  own comment calls a guess to be replaced "once this actually happens". That
  placeholder is copied here **with attribution and the comment quoted**, rather
  than replaced with a judgement of our own, so upstream's eventual correction is
  inherited instead of diverged from. The reason to prefer upstream's guess over
  our own narrower answer: the consumer of this list is pip's own tag logic, and
  a tag naming a nonexistent glibc is inert — no wheel carries it, so it matches
  nothing — whereas a *missing* tag is a false negative that would have us
  decline a wheel pip on the same host would install.

### Added

- `tags`: PEP 703 free-threaded CPython targets, via the new `Target.FreeThreaded`.
  A free-threaded target takes `cp313-cp313t-<platform>` as its exact ABI, and it
  does **not** accept `abi3` wheels — the GIL-enabled stable ABI is a different
  ABI, not a superset. Its stable-ABI tier is PEP 803's `abi3t` instead, both for
  the target's own version and across the whole descending walk down to `cp32`.
  Measured against `pypa/packaging` 26.2, whose `_abi3_applies` is explicitly
  false for threaded builds. Requires CPython 3.13 or later, matching the floor
  upstream puts on the `t` abiflag; `Compile` rejects it elsewhere, and rejects
  it entirely for non-CPython implementations.

- `tags`: PyPy targets, via `Implementation: "pp"` and the new
  `Target.ImplMajor`/`ImplMinor` (the *implementation's* version, as distinct
  from the Python version: PyPy 7.3 on Python 3.10 is `pypy310_pp73`). These
  route through upstream's `generic_tags` path rather than `cpython_tags`:
  `pp310-pypy310_pp73-<platform>`, then `pp310-none-<platform>`, then the
  compatible tier — whose interpreter-any entry is the **major-only**
  `pp3-none-any`, not `pp310-none-any`. There is no `abi3` tier; `abi3` is a
  CPython concept. Leaving `ImplMajor`/`ImplMinor` unset means "PyPy version
  unknown" and simply omits the implementation-ABI tier.

  Previously `Implementation: "pp"` was rejected by `Compile`, so this only
  widens what is accepted.

- `tags`: macOS 10.x targets, and the pre-11 compatibility tail that macOS 11+
  targets should always have carried. **A macOS 11-or-later target now generates
  additional platform tags it did not before** (`macosx_10_16` down to
  `macosx_10_4`, with the full format list on x86_64 and `universal2` alone on
  arm64), ranked below every macOS 11+ tag. A wheel that was previously judged
  incompatible with such a target may now match; nothing that previously matched
  stops matching, and no ordering among the pre-existing tags changed. A declared
  10.x target instead walks the *minor* version, as macOS's pre-11 numbering
  requires, and emits nothing below `macosx_10_4`, where upstream's
  `_mac_binary_formats` defines no x86_64 format at all.

  macOS 10.x is accepted for `x86_64` only, which is a deliberate divergence from
  `pypa/packaging`: it would answer a 10.x arm64 request with
  `macosx_10_<n>_arm64` tags, because it only ever describes the host it is
  running on. Apple silicon shipped with macOS 11, so as a *declared* target that
  combination can only be a mistake, and `Compile` rejects it.

- `tags`: `Baseline`, `Baselines`, `LookupBaseline` and `BaselinesFor` — a
  compiled-in table of the libc version well-known Linux distribution releases
  ship, layered over the `>=` comparison PEP 600 and PEP 656 actually specify.
  `LookupBaseline` returns `(Baseline, bool)`, and `base.Apply(t)` fills a
  `Target`'s libc fields from a distribution name:

  ```go
  base, ok := tags.LookupBaseline("ubuntu", "22.04")
  m, err := base.Apply(target).Compile()
  ```

  `BaselinesFor("manylinux_2_28_x86_64")` reports which
  recorded releases can run a wheel carrying that tag, legacy `manylinux1`/`2010`/
  `2014` aliases included. The version numbers are derived mechanically from the
  distributions' own package repositories; see `tags/data/gen_distro_baselines.py`
  for the source, the filters, and how to regenerate the table. The table is
  embedded, never fetched — nothing in `tags` reaches the network.

### Previously undocumented, shipped in 0.1.0

> ⚠️ **Recorded late.** The two changes below shipped in **`v0.1.0`** (commit
> `d097655`) and appear nowhere in this file. They are documented here rather than
> in the `[0.1.0]` section because that release is tagged and the Go module proxy
> has served it; **a published section is immutable** and backdating into one would
> claim the release contained a note it did not. See the note at the end of this
> section about what that implies for anyone assessing an upgrade.
>
> They were found by the PPM migration work (rstudio/package-manager#18634) by
> **diffing the two modules on identical input**, not by reading this changelog —
> which is exactly why they were found at all. Measured figures below come from
> that exercise.

- **Prefix matching and `~=` returned wrong answers, on both the Python and R
  paths.** `padVersion` derived the right-hand version's non-numeric remainder by
  slicing the **left**-hand version (`rightRest := left[len(rightRelease):]`), so
  the padded right-hand side was assembled partly out of the left-hand version's
  segments. This affected every `==X.*`, `!=X.*` and `~=` comparison whose two
  sides had release segments of different lengths.

  **Measured over the production PyPI corpus: 349 of 135,204 specifier sets change
  their answer.** Of 928 flipped (specifier, version) pairs, `pypa/packaging` 26.2
  agrees with the **new** behavior **915** times and with the old **13** times.

  ⚠️ **Correction.** Those 13 were previously described here as *"a separate,
  pre-existing epoch divergence that this change neither caused nor fixed"*. **That was
  wrong on both counts, and the correction matters more than the original claim.** They
  are neither separate nor pre-existing: the retired module answered *correctly* on them,
  the change made them *wrong*, and the proximate cause is `padVersion` itself — the very
  function this entry credits with a fix. `==0.0.0.*` began matching `1!1.0` because
  `versionSplit` does not prepend the epoch, so `"1!1"` failed the digit test, was dropped
  by the filter, and the padding loops' under-counting made the two sides coincidentally
  equal.

  So the honest summary of `padVersion` across `v0.1.0` → `v0.4.0` is: it fixed 915 pairs
  and **broke 13**, and both the residual under-padding and the epoch regression are fixed
  under `## [Unreleased]` above, verified at 0 of 82 against an oracle that sweeps
  multi-segment gaps.

- **`NewRSpecifiers` silently discarded the sanitizer argument it was given** and
  forwarded an identity function instead, so a caller normalizing a non-standard
  version token before PEP 440 parsing had that normalization ignored. Four CRAN
  call sites in PPM pass a sanitizer.

  **Measured: 0 differences over real CRAN data** (2,814 constraints), because a
  difference requires a character outside `[0-9.]` in the version operand and real
  CRAN constraints contain none. On an adversarial corpus, 1,447 of 135,204 change.

  ⚠️ This one is **invisible in `String()`**, which renders the pre-sanitize text.
  A consumer comparing rendered output would have seen no difference at all while
  the matching answers changed underneath it — so the natural way to check for it
  does not work.

> ### ⚠️ If you are assessing an upgrade, diff behavior — do not read this file
>
> This module has now demonstrably shipped **semantic changes with no changelog
> entry**, and the two above were the largest observable effects in the whole
> `v0.1.1` → `v0.4.0` range. One of them was additionally invisible in `String()`.
> A changelog is a best-effort human artifact and CI does not validate it; the only
> reliable method is to run both versions over your own inputs and compare, which
> is how these were found.

### Breaking

- 🔴 **`v0.4.0` shipped a zero-padding bug that made `==X.*`, `!=X.*` and `~=` answer
  wrongly, and a new epoch regression. If you are on `v0.4.0`, upgrade.**

  Two defects, both fixed here. They are stated bluntly because a repository server
  built on the broken code **serves versions pip excludes**.

  **The padding bug.** `padVersion`'s two zero-padding loops were written
  `for i := 0; i < len(a)-len(b); i++` while *appending to `b` inside the loop*, so the
  bound was re-evaluated every iteration and shrank as the slice grew. They appended
  **⌈d/2⌉ zeros for a gap of d segments**, not `d`. Traced for a gap of 3: `i=0`, `0<3`,
  append (b now 3); `i=1`, `1<2`, append (b now 4); `i=2`, `2<1`, stop — two zeros where
  three were needed.

  | specifier | version | `v0.4.0` | `packaging` 26.2 |
  |---|---|---|---|
  | `==2.0.*` | `2` | true | True ✓ |
  | `==2.0.0.*` | `2` | **false** | **True** ✗ |
  | `!=7.0.0.*` | `7` | **true** | **False** ✗ |
  | `~=2.0.0.0` | `2` | **false** | **True** ✗ |
  | `==2.0.0.0.*` | `2` | **false** | **True** ✗ |

  ⚠️ `!=7.0.0.*` matching `7` is the customer-visible one: a server **serves** a version
  pip **excludes**. In PPM it is reachable from arbitrary client input on
  `POST /__api__/repos/:id/filter/packages`.

  ⚠️ **Why this survived a rewrite, a release, and a changelog claim.** `⌈1/2⌉ == 1`, so a
  gap of **one** segment is padded correctly by accident — and every pre-existing
  regression case in this area was a 1-segment gap. `v0.4.0`'s changelog asserted the
  padding worked "as PEP 440 requires"; **that was true only for a 1-segment gap.** The
  new table sweeps gaps of 1–4 in both directions.

  **The epoch regression.** `versionSplit` did not prepend the epoch the way upstream's
  `_version_split` does, so `"1!1.0"` split to `["1!1", "0"]`; the digit filter then
  dropped `"1!1"` entirely, and the under-padding made the two sides coincidentally equal
  — so **`==0.0.0.*` MATCHED `1!1.0`**. The retired `go-pep440-version` answered `false`
  here and `packaging` 26.2 answers `False`, so this was a regression *introduced* by the
  earlier `padVersion` change, not an inherited defect.

  ⚠️ **This corrects a claim made in this changelog.** The entry below about `padVersion`
  described "13 pairs where the old answer agreed with `packaging`" as *"a separate
  pre-existing epoch divergence"*. **That framing was wrong**: they are neither separate
  nor pre-existing. The old module was correct, the new one was wrong, and the proximate
  cause was the very function the release claimed to have fixed. The corrected framing is
  in that entry.

  **Which fix is load-bearing, measured rather than assumed:** fixing the padding loop
  *alone* takes the 82-row oracle from **30 divergences to 7**, and it removes every epoch
  false-positive — so the under-padding, not the missing epoch prepend, was the proximate
  cause of `==0.0.0.*` matching `1!1.0`. The remaining 7 need the epoch prepend and
  suffix-aware padding. Both loops, the digit filter, and the split are now a direct port
  of upstream's `_version_split` / `_numeric_prefix_len` / `_left_pad`, verified at **0 of
  82**.

  **Blast radius, measured against `v0.4.0` itself** over 28,528 distinct specifier tokens
  from the production PyPI corpus plus real CRAN constraints (1,926 of them wildcard or
  `~=`), across a 24-version panel:

  - parse acceptance: **0 newly accepted, 0 newly rejected** — this is a matching fix;
  - match results: **2 tokens change**, `==2.0.*` and `!=2.0.*`, both on the version
    `2rc1`. `==2.0.*` now matches it and `!=2.0.*` no longer does, which is what
    `packaging` 26.2 answers (`True` / `False`); `v0.4.0` had both backwards.

  Instrument validated: 7 of 8 synthetic multi-segment controls appended to the corpus do
  flip. (The 8th, `==1!1.0.0.*`, needs the version `1!1` which the panel does not carry;
  it is covered directly by the oracle table.) The small real-world count reflects that
  multi-segment-gap wildcards barely occur in real constraint data — **not** that the bug
  was harmless, since it is reachable from arbitrary client input.

- **A wildcard may no longer be combined with a pre-release.** `==1.0a1.*`,
  `!=2.0rc1.*` and `==1.0alpha3.*` previously parsed and are now rejected, as PEP 440
  requires and as upstream does.

  `validate()` guarded a wildcard against a dev, post or local version but never against
  a **pre-release**, so a prefix match on a pre-release was silently accepted. It cannot
  mean anything: the wildcard covers the release segment, which is exactly where the
  pre-release marker would have to sit.

  **Measured over the production PyPI snapshot** (25,457 distinct specifier tokens
  extracted from 932,861 packages): **0 newly rejected**. 1,664 wildcard specifiers occur
  in that corpus and not one combines a wildcard with a pre-release. **Measured over real
  CRAN data for the R path** (`NewRSpecifiers`): **0 newly rejected** out of 59,139
  constraint occurrences. Both null results were instrumented — the extraction pattern
  was proved to find the four synthetic pre-release-wildcard shapes it is looking for, and
  the differential harness was proved to report these three specifiers flipping from
  accepted to rejected when they are appended to the corpus.

- `WithPreRelease(true)` no longer suppresses the operator-level pre-release guards.

  It used to set a flag on the `Version` being tested that made
  `Version.IsPreRelease()` report **false for a version that plainly is a pre-release**,
  which disabled the guards inside `specifierLessThan` and `specifierGreaterThan`. The
  observable effect was that `<2` matched `2.0.dev1`. Measured against
  `pypa/packaging` 26.2, `Specifier("<2").contains("2.0.dev1")` is `False` with
  `prereleases=True`, with `prereleases=False`, and with the default — the guard is not
  a pre-release *policy* at all, it is part of what `<` means.

  That flag conflated two different things. PEP 440's pre-release rule governs which
  candidates an installer **offers**; the operator guards govern which versions a
  specifier **matches**. A pre-release does satisfy `>=1.0` — verified against the
  reference implementation — it is merely passed over while a final release is also
  available. The flag has been removed, so `Version.IsPreRelease()` is now a property of
  the version alone and nothing can override it.

  One existing assertion pinned the old behavior (`TestVersion_CheckWithPreRelease`
  asserted `2.0a1` satisfies `<2` under `WithPreRelease(true)`) and has been corrected.

  `WithPreRelease` is now deprecated in favor of `WithPreReleases`. `WithPreRelease(true)`
  maps to `PreReleasesInclude` and `WithPreRelease(false)` to `PreReleasesAuto` — `false`
  never meant "exclude" here, it meant "no override".

- `Specifiers.String()` now renders each specifier normalized instead of echoing the
  input text. `NewSpecifiers("< 2").String()` was `"< 2"` and is now `"<2"`, matching
  upstream's `str(SpecifierSet("< 2"))`.

  `Requirement.String()` is unaffected: `internal/pep508`'s `normalizeSpecifierClause`
  already strips that whitespace before the string reaches `version.NewSpecifiers`, so
  the two levels previously disagreed and now agree. The `requirement/` conformance
  suite passes unchanged.

  ⚠️ Input **order** is still preserved, which upstream does not do — it sorts its
  members, so `SpecifierSet(">=1,<2")` renders as `"<2,>=1"`. Left as a deliberate
  divergence: the OR-of-ANDs shape this type carries for the R path (`a || b`) has no
  upstream counterpart to sort within.

### Notes

- **`~=1.0c1` and `~=1.0rc1` answer differently, and that is conformance, not a bug.**
  PEP 440 calls `c` an alias for `rc`, so this looks wrong; `packaging` 26.2 does the same
  thing, measured:

  ```
  SpecifierSet("~=1.0c1").contains("1.1")   -> False
  SpecifierSet("~=1.0rc1").contains("1.1")  -> True
  ```

  The cause is a mismatch between two upstream tables: `_prefix_regex` includes `c` (so
  `0c1` splits into `0` + `c1`) while `_is_not_suffix` does not (so the resulting `c1`
  counts as release rather than suffix), making the derived prefix one component narrower.
  `c` is the only alias in that gap — `alpha`/`beta` are caught incidentally because the
  check is a prefix match, and `pre`/`preview`/`r`/`rev` never match `_prefix_regex`.

  ⚠️ **Two candidate fixes were measured and both make conformance worse.** Adding `"c"`
  to the suffix list moves `~=1.0c1` away from the reference. Normalizing the operand
  through the parser before deriving the prefix — the structural fix, which
  `specifierEqual` legitimately uses — turns **0 divergences into 6**, additionally
  breaking `~=1.0.pre1`, `~=1.0.preview1`, `~=1.0.r1`, `~=1.0.rev1` and `~=1.0.c1`,
  because upstream derives the prefix from the **raw** operand text.

  A new **410-row sweep** covers every PEP 440 pre/post alias against every permitted
  separator for `~=` and wildcard equality, measured against `packaging` 26.2: **0
  divergences**. ⚠️ Upstream's own test suite does not exercise `c` under `~=`, so the
  ported conformance tables cannot catch a change here — verified, they stay green under
  the broken variant. This sweep is the only thing holding it, and `isNotSuffix` now
  carries a "do not add c" note explaining why.

### Added

- `Specifier`, the exported **singular** specifier, with `Operator()`, `Version()`,
  `Original()`, `String()`, `Check()`, `Contains()`, `ContainsVersion()`, `Filter()`,
  `FilterVersions()`, `PreReleases()` and `Equal()`. Built with `NewSpecifier`, or read
  off a set with `Specifiers.List()`. Previously only the *set* was public, exposing
  just `Check` and `String`.

  `Specifier.Version()` returns the operand **as written** rather than normalized
  (`NewSpecifier(">=  v1.0  ").Version()` is `"v1.0"`), which is what upstream does.
  `Equal` canonicalizes instead: `==2.8.0` equals `==2.8`, but `~=1.18.0` does **not**
  equal `~=1.18`, because trailing zeros change which versions `~=` accepts.

  `NewSpecifier` rejects a **comma in any position** — `">=1,<2"`, `">=1,"`, `",>=1"`
  and `","` are all errors — because a comma is set punctuation with no meaning inside
  one specifier. Upstream agrees: `Specifier` raises `InvalidSpecifier` for every one of
  those while the corresponding `SpecifierSet` calls all succeed.

  ⚠️ It has its own **anchored single-constraint grammar** rather than borrowing the set
  grammar. An earlier draft validated with the set grammar, which tolerates a trailing
  comma deliberately, so `NewSpecifier(">=1,")` was accepted and silently yielded the
  single specifier `>=1` — contradicting this constructor's own documented contract. The
  strictness the doc comment promised was being delivered by accident, and only for the
  comma positions the set grammar happened to reject. A singular constructor validating
  with the plural grammar is a coupling that breaks silently whenever the plural grammar
  moves; the two are now independent, with a test asserting the set constructor still
  accepts the trailing comma the singular one rejects.

- `PreReleases`, a three-state pre-release policy (`PreReleasesAuto`,
  `PreReleasesInclude`, `PreReleasesExclude`) with the `WithPreReleases` option, which
  works both as a `SpecifierOption` at construction and as a `FilterOption` overriding it
  for a single call. `PreReleasesAuto` is the zero value and derives the policy from the
  specifier per PEP 440, which a bool cannot express.

  ⚠️ The set-level and specifier-level derivations are deliberately asymmetric, as
  upstream's are: `Specifier(">=1.0").PreReleases()` is `PreReleasesExclude` while
  `NewSpecifiers(">=1.0").PreReleases()` is `PreReleasesAuto`. That is what lets a set
  fall back to offering a pre-release when nothing else matched.

- `Filter` / `Contains` on both types, implementing PEP 440 candidate **selection**:
  pre-releases are held back while any final release matches, and offered when none
  does. `Contains` is defined as "`Filter` of one item is non-empty", exactly as
  upstream defines it, so the two cannot disagree.

- A **string-operand** query path. `Contains` takes a raw `string`, so a non-PEP 440
  operand is finally expressible: `NewSpecifier("===lolwat").Contains("lolwat")` is
  true. This was previously impossible — `Check` takes a `version.Version` and
  `version.Parse("lolwat")` fails, so there was no way to pass the value in.

  `Contains` (string) and `ContainsVersion` (parsed) differ only for `===`, which
  compares the caller's spelling: `===1.1` contains `Version("1.01")` but not the
  *string* `"1.01"`. That distinction is upstream's and is now testable.

- `FilterBy`, a generic free function providing upstream's `key=` parameter for
  filtering a slice of arbitrary values by a version field. It is a function rather than
  a method because Go methods cannot take type parameters.

- `Specifiers.Len()`, `Specifiers.List()`, `Specifiers.Equal()`, `Specifiers.And()`,
  `Specifiers.ContainsInstalled()` and `NewSpecifiersFrom()`.

  `And` combines the two SETS' pre-release policies rather than dropping them, and
  returns `ErrPreReleaseConflict` when they contradict (one `Include`, one `Exclude`),
  where upstream raises `ValueError`. `Equal` is blind to order and duplicates.

  `And` **deduplicates** its members: `NewSpecifiers(">=1.0").And(NewSpecifiers(">=1.0"))`
  has `Len()` 1 and renders `">=1.0"`. Deduplication is canonical rather than textual, so
  `">=1.0.0"` and `">=1"` also collapse, while `"~=1.18.0"` and `"~=1.18"` do not (their
  trailing zero changes which versions they accept).

  ⚠️ **A previous draft of this entry claimed `len(... & ...) == 2` as deliberate upstream
  parity. That claim was wrong and has been removed.** It is true only of a *fresh*
  upstream object: `packaging` 26.2 deduplicates lazily in `_canonical_specs()`, so
  `len(c)` is 2, then `str(c)` is `">=1.0"`, and `len(c)` is then **1**. The 2 was a
  transient pre-canonicalization artifact of upstream's caching — the very thing this
  port declares non-portable — and it made the count depend on which method a caller
  happened to invoke first. Matching was never affected either way, since a conjunction
  is idempotent; this is purely about what `Len` and `String` report.

  ⚠️ **Member pre-release policies are left alone.** `And` and `NewSpecifiersFrom` set
  only the *set's* policy, matching upstream, whose `__and__` never touches a member's
  `_prereleases`. An earlier draft re-stamped every member with the combined policy,
  which could **erase** a member's explicit policy and then let autodetection reach the
  opposite answer: a member built with `PreReleasesExclude` on the operand `>=1.0.dev1`
  became `Auto`, autodetected `Include` off the `.dev1`, and flipped the whole set's
  resolved policy — so the combined set offered a pre-release the original had held back.

  ⚠️ **`And` and `Equal` respect this type's OR-of-ANDs shape**, which upstream has no
  equivalent of (the `||` operator is this package's extension for the R constraint
  path). `And` **distributes**: `(A||B) AND C` is `(A,C) || (B,C)`, not `A AND B AND C`.
  `Equal` compares the set of canonicalized AND-groups, so `">=1||<2"` does **not** equal
  `">=1,<2"` — they hold the same members but mean opposite things, the first admitting
  every version and the second only their intersection. For a single-group set, which is
  everything a Python-style comma-separated string produces, both reduce exactly to
  upstream's behavior.

  ⚠️ **`List()` is for iteration, not semantics.** It flattens across OR-groups, so it
  cannot be used to decide what a set matches or whether two sets are the same. Its doc
  comment says so. `Len()` likewise counts members across all groups.

  A member read off a set via `List()` reports **its own** pre-release policy, not the
  set's, matching upstream: `list(SpecifierSet(">=1.0.dev1", prereleases=False))[0].prereleases`
  is `True` in `packaging` 26.2 while the set's is `False`. An earlier draft stamped the
  set's policy onto every member at parse time, so the two were indistinguishable.

- **"Constrains nothing" now means the same thing on both axes.** Four spellings — the
  zero-value `Specifier`, the zero-value `Specifiers`, `NewSpecifiers("")`, and a set
  holding a zero-value member — agree on matching *and* on pre-release selection.

  Two defects were involved, and the second was introduced by the fix for the first:

  1. **Matching axis.** `Specifier{}.Contains("1.0")` was true (via `Check`'s nil guard)
     while `Specifier{}.Contains("lolwat")` was false, because the unparseable branch
     admitted a non-version only for `===`. `NewSpecifiers("").Contains("lolwat")` is
     true, so the spellings disagreed on one input class. Additionally
     `NewSpecifiersFrom([]Specifier{{}}).Contains("lolwat")` was false, because
     `allArbitraryMatch` re-tested `op == "==="` inline instead of sharing the predicate —
     two spellings of the same test in two places, which is how they drifted. There is
     now one, `admitsUnparseable`.

  2. ⚠️ **Selection axis.** The first fix short-circuited on a nil operator function by
     filling the result with `true` and returning **before** the pre-release logic. That
     made `Specifier{}.Filter(["1.0", "1.1a1"])` offer the pre-release *even though a final
     release was available*, and made `WithPreReleases(PreReleasesExclude)` silently
     unable to exclude anything — an explicit caller override ignored.

  The root cause of the second is worth stating because this change's history hit it three
  separate times: **"constrains nothing" is a statement about MATCHING, not about
  SELECTION.** The operator admitting every version says nothing about which of the
  matching versions are then offered as candidates; that axis still has to run. A nil
  operator function is now a flag consumed by the filter loop rather than an early return
  that skips everything downstream.

  A companion test asserts all four spellings agree on `Filter` output with a pre-release
  present, with a lone pre-release, and under each explicit policy. The absence of exactly
  that test is what let the second defect through.

- **`~=` no longer panics on an operand that is entirely a post/dev suffix.**
  `specifierCompatible` derives its prefix by taking release components up to the first
  suffix and dropping the last one; an operand such as `dev1` or `post1` leaves nothing to
  drop, and the slice was `[:-1]` — `slice bounds out of range`.

  ⚠️ Not reachable through the public API (the grammar validates a `~=` operand), but it
  was reachable from inside the package and therefore from any new caller, which is what
  the exported `Specifier` and `Filter` are. Worth recording separately from the
  `MustParse` hardening below because the *test* for that hardening did not cover it: its
  operand list (`"lolwat"`, `""`, `"not a version"`, `"1.2.3.4.5-garbage"`) contains no
  member that triggers this line, so it exercised every operator except the one that could
  crash. The operand list now includes the suffix-only shapes.

- `marker.Environment.With(map[string]string)`, `Environment.Lookup(name)` and
  `marker.VariableNames()`: the override seam a **partial** marker environment needs.

  Upstream's `Marker.evaluate` takes a partial dict and keeps the live interpreter's
  value for every key the caller left out. The naive Go translation is a struct literal,
  which zero-fills instead — so `Environment{OsName: "foo"}` silently sets
  `python_version` to `""` and **changes the answer** of any marker touching it, with no
  error reported. `With` overrides onto an explicit base, preserving the distinction
  between "set to the empty string" and "never mentioned". An unrecognized variable name
  is an error rather than a silent no-op.

### Fixed

- `NewSpecifiers("")` is now the universal set instead of an error. Upstream treats
  `SpecifierSet('')` as valid, of length zero, and containing every version. The 0.3.0
  fix covered only the zero-value/no-groups arm; this is the empty-input arm that
  survived it.

- **A blank comma-separated item is now dropped rather than rejected**, matching
  upstream. `",>=1"`, `",,>=1"`, `">=1,,<2"` and `">=1 , , <2"` previously errored and
  now parse; `packaging` 26.2 accepts all of them, because
  `SpecifierSet.__init__` does `[s.strip() for s in specifiers.split(",") if s.strip()]`.
  A comma-only input (`","`, `",,"`, `" , "`) is the universal set, which is also what
  `SpecifierSet(",")` is. A trailing comma was already tolerated and still is.

  This is a widening. Measured over the production PyPI corpus plus real CRAN
  constraints (28,528 distinct inputs across both paths): **0 newly rejected and 0
  newly accepted** — no real constraint in either corpus has a leading or doubled
  comma, so this is a pure conformance fix with no observable effect on real data.
  The harness was positive-controlled: the six synthetic comma shapes all flip from
  rejected to accepted on both paths.

  ⚠️ **The comma between two constraints is still required.** `">=1<2"` and
  `">=1 <2"` remain errors (see 0.4.0). Only *blank* items are dropped, and what
  survives is re-joined with commas and revalidated, so dropping them cannot smuggle
  an adjacent pair past the check.

  ⚠️ **The tolerance stops at the `||` boundary**, and this is the one place the
  package deliberately stops short of upstream. `">=1||,"` is an **error**, not
  universal. Upstream has no `||` and so has no opinion; but since `||` is an OR and
  an empty AND-group matches everything, treating a comma-only *segment* as universal
  would let a stray comma disable the whole constraint — the same failure mode as a
  stray `||`, described below.

  ⚠️ **Only a wholly blank input is universal.** A blank `||` segment is an error:
  `">=1||"`, `"||>=1"` and `">=1||||<2"` are rejected. Since `||` is an OR and an empty
  AND-group matches everything, allowing one would mean a trailing-`||` typo *disabled*
  the constraint rather than narrowing it — `">=1||"` would admit `0.1` — with nothing
  erroring and nothing logged. Behavior is unchanged from 0.4.0, where such input was
  also an error. Measured against real CRAN data for the R path: `||` does not occur at
  all in 59,139 constraint occurrences, so nothing real is affected.

- The six `MustParse` calls on the matching hot path (`version/specifier.go`) no longer
  panic on an operand that is not a valid version; a comparison that cannot be made
  yields no match.

  ⚠️ Honest scope: these were **not** reachable through the public API before this
  change, and are not now — every operand except `===` is validated at construction, and
  `===` never reaches those functions. But "unreachable" was a property of the *callers*,
  and the exported `Specifier` plus `Filter` are new callers that drive them with
  whatever operand they hold. The regression test builds the shape directly and was
  verified to panic without the fix.

- **Specifier parsing is now case-insensitive, matching version parsing.**
  `specifierRegexp` carried the `(?i)` flag and the `validConstraintRegexp` gate did not,
  so the two disagreed: `==1.0a1` parsed while `==1.0A1` was rejected before the parser
  ever saw it. PEP 440 versions are case-insensitive, and upstream accepts every
  upper-case spelling (`==1.0DEV`, `==1.0ALPHA1`, `>=7.9A1`, `~=1.0.POST1`, …). This was
  the single largest source of conformance failures — 303 of 358.

  This is a pure widening: **874** of the production corpus's 25,457 distinct specifier
  tokens are newly accepted and **0** are newly rejected.

- **A vertical tab is accepted as surrounding whitespace in a specifier.** Go's `\s` is
  `[\t\n\f\r ]` and excludes `\v` (0x0B) where Python's includes it, so `<=  \r \f \v
  v1.0` was rejected. `versionRegex` had already been fixed for this; the two specifier
  patterns had not.

- **Four PEP 440 matching rules corrected**, all found by the ported tables and all now
  agreeing with `pypa/packaging` 26.2:

  - **`<V` and a pre-release of V.** The guard compared *base versions*, so for the spec
    `1.0.post1` it treated `1.0.dev0` as "a pre-release of the specified version" —
    both have base version 1.0. But `1.0.dev0` is a pre-release of `1.0`, not of
    `1.0.post1`. Now compared against the earliest pre-release of the spec
    (upstream's `_earliest_prerelease`), which is where PEP 440 draws the boundary.
  - **`>V` and a post-release of V.** Same base-version error in the other direction: for
    the spec `1.0a1` it excluded `1.0.post0`, which is a post-release of `1.0`, not of
    `1.0a1`. Now uses upstream's `_post_base`.
  - **`>V` and a local version of V.** "A local version of V" means one whose *public*
    part equals V, pre/post/dev included. Comparing base versions made `>1.0a1` wrongly
    reject `1.0a2+local`.
  - **Prefix matching and `~=`.** `versionSplit` did not split the epoch off as its own
    component, so `==0!2.*` could not match `2`; and padding happened between the two
    sides rather than up to the spec's numeric width, so `2` did not match `==2.0.0.*`.
    `~=` derived its prefix by breaking only on `post`/`dev`, so a pre-release operand
    (`~=1.0a1`) produced the wrong prefix. The upstream helpers (`_version_split`,
    `_version_join`, `_is_not_suffix`, `_numeric_prefix_len`, `_left_pad`) are now ported
    directly.

  **Measured over the production corpus:** 12 of 25,457 distinct specifier tokens change
  their match results — all `>`/`<` against a pre-release or post-release operand
  (`>1a2`, `>1rc1`, `<1r`, …). Every one of those 12, plus 5 synthetic controls, was
  checked against `pypa/packaging` 26.2 over a 19-version panel: **0 of 17 agreed with the
  reference before, 17 of 17 agree after.** No rendered form changed.

### Added

- **Conformance tables ported from `pypa/packaging`'s `tests/test_specifiers.py`**
  (`version/specifier_conformance_test.go`, `version/specifierset_conformance_test.go`),
  pinned at `4eb0753dba8fcaaac8eb75463374e448f0931558`. Attribution is in `NOTICE`.

  **1,613 Go leaf subtests** (1,649 counting the table parents), of which **358 failed
  against the pre-fix library**.

  Every expectation was cross-checked against two independent sources — the literal in
  the pinned upstream file *and* what the installed `packaging` 26.2 actually answers — so
  a stale literal cannot be baked in silently. All of them agreed.

  **Denominator, stated explicitly**, because an earlier draft of this entry got it wrong.
  `tests/test_specifiers.py` at that commit collects **2,031 test cases** from 116 test
  functions; **1,985** of those come from the 70 parametrized functions and the remaining
  46 from unparametrized ones. (Reconciliation: 1,939 cases with `VERSIONS` unresolved,
  plus the 92 entries of `VERSIONS` imported from `tests/test_version.py`, is 2,031.)

  ⚠️ The earlier figure of "1,735 parametrized cases" was **wrong and is withdrawn**. It
  came from a counter that only evaluated *module-level* assignments, so every
  `parametrize` referring to `TestIsUnsatisfiable`'s `UNSATISFIABLE`/`SATISFIABLE`
  **ClassVars** — declared inside the class — failed to evaluate and was silently counted
  as one case instead of its real size. It also coincidentally equalled the sum of three
  approximate buckets quoted alongside it, which is precisely why an unreconciled figure
  should not have been presented as exact.

  Not ported, with the reason recorded in each file's header: the interval subsystem
  behind `is_subset`/`is_superset`/`is_disjoint`/`is_unsatisfiable`, pickling, and the
  Python-implementation internals (`__match_args__`, `__hash__`, one-element caches,
  construction laziness, `to_range` equivalence).

  ⚠️ **The size of that scope cut was also understated.** The four set-relation and
  unsatisfiability APIs account for **259 cases**, not the "~25" previously claimed — a
  ~10× understatement, because `TestIsUnsatisfiable` alone is **222** cases (77
  unsatisfiable + 87 satisfiable + 23 + 17 + assorted). `TestSpecifierInternal` is a
  further 18 and `TestSpecifierSetToRangeEquivalence` 290. The cut is a considered
  decision, not a small one: those APIs rest on packaging 26.2's interval machinery
  (`_to_ranges`, `_intersect_ranges`, `_LowerBound`/`_UpperBound`), which has no
  counterpart in this module.

### Notes

- The 163 rows of the hand-written `TestVersion_Check` table were audited against
  `packaging` 26.2. **No row disagrees with the reference** where both implementations
  parse the input; the only flagged rows are this package's four documented deliberate
  extensions (a bare version, the `=` operator, `*` for "any", and `||` for the R path).

## [0.4.0] - 2026-08-10

### Breaking

- A comma is required between version constraints in a specifier set. `>=1.0<2.0`,
  `>= 7 < 10` and `>= 1.0 != 1.3.4.* < 2.0` previously parsed and are now rejected, as
  PEP 440 requires and as upstream does.

  They did not merely parse. `validConstraintRegexp` made the separator optional, and
  combined with the deliberately-admitted empty operator (a bare version is a valid
  constraint) it **rendered a comma the input never contained**: `==0.1dev10.3` became the
  constraint `==0.1dev10` plus a bare-version constraint `3`, rendering `==0.1dev10,3`. That
  is a fabricated constraint boundary, the same defect class as the tokenizer fix in 0.3.0
  reached by a different route, and it completes that fix.

  **Measured over the production PyPI snapshot** (2,804,136 distinct requirement strings):
  exactly **21 newly rejected, 0 newly accepted**. Every one is a version operand whose
  match is a proper prefix leaving a valid second token, so every one previously rendered a
  comma from nowhere. All sampled forms were confirmed rejected by `pypa/packaging` 26.2, so
  this closes a divergence rather than creating one.

  **Measured over real CRAN data for the R path** (`NewRSpecifiers`, which PPM uses for R
  constraint parsing): **no change at all** — 58,656 constraint occurrences, 2,939 distinct
  expressions, identical accept/reject before and after. R constraints in practice are a
  single operator and version; the corpus contains no comma-less pair. The change was
  verified to actually reject six adjacency shapes and to leave twelve load-bearing forms
  untouched, so that null result reflects the data rather than an inert change.

  **Deliberately unchanged:** a bare version is still a valid constraint (PPM passes one
  through `NewRSpecifiers`; narrowing it is tracked separately in
  rstudio/package-manager#18634), and a trailing comma is still tolerated, which upstream
  also accepts. Narrowing one thing at a time is what keeps the blast radius measurable.

  ⚠️ The Python and R entry points diverge on dash-containing input, by design:
  `newRSpecifiers` rewrites `-` to `.` before validating, so `>=0-12.1` is the single
  constraint `>=0.12.1` there, while on the Python path PEP 440 reads `0-12` as the
  post-release `0.post12` and the trailing `.1` makes it an adjacent pair. There is a test
  pinning both halves.

### Fixed

- Five `TestVersion_Check` cases were written space-separated (`>= 1.0 != 1.3.4.* < 2.0`)
  and asserted as valid, pinning a leniency the reference implementation does not have.
  Measured against `pypa/packaging` 26.2, that form raises `InvalidSpecifier` while the
  comma form parses. Rewritten to the comma-separated form PEP 440 actually uses; the intent
  of each case (the conjunction) is unchanged.

## [0.3.1] - 2026-08-07

This section documents a release that was tagged while its entries still sat under
`[Unreleased]`, so `v0.3.1` shipped undated. The entries are reproduced here unchanged.

### Fixed

- No method on a zero-value `Version` panics. Eight of the thirteen exported methods did:
  `String`, `BaseVersion` and `Public` indexed `release[0]` on a nil slice, and all six
  comparison methods inherited it because `Compare` calls `String` as its equality fast
  path. A zero `Version` now renders as `""` and sorts below every parsed version, with two
  zero values comparing equal. No version `Parse` accepts can render as `""` — the grammar
  requires a release segment — so the empty string cannot collide with a real version.

  A panicking `String` method is worse than most panics because `fmt` **recovers** it:
  `fmt.Errorf("%s", v)` returned an error whose message contained
  `%!s(PANIC=String method: runtime error: index out of range [0] with length 0)` and
  reported no failure, so the defect was silently swallowed at the call sites most likely
  to reach it, while a direct `String()` call crashed the process.
- `real.Compare(Version{})` no longer panics with a nil pointer dereference. A zero
  `Version`'s comparison key holds nil `Part` interfaces, and the underlying
  `Parts.IsAny` ranges over elements calling `IsAny()` on each without a nil check, so the
  panic fired before any element was compared — and only when the zero value was the
  *argument*, which is why `Version{}.Compare(real)` returned an answer while the reverse
  crashed. `Compare` now decides from the release segment before building a key.
- `Compare` pads both release segments to the longer of the two. It previously padded the
  second to its own length, which is a no-op. **No behavior changes for parsed versions** —
  the underlying comparison tolerated the resulting length mismatch and returned the right
  answer, verified across nine pairs with differing segment counts in both directions — so
  this was latent rather than wrong. It became reachable only through a nil release.

## [0.3.0] - 2026-08-07

Finishes the conformance work `0.2.0` began, and corrects the module's attribution.

The three behavior changes below were originally written into `0.2.0`'s section on the
belief that its tag had not yet been cut. It had: `v0.2.0` was published on 2026-08-03
at `3dfc5dc` and a Go module tag cannot be moved once the module proxy has seen it. So
they ship here instead, and `0.2.0`'s section no longer lists them. **If you read that
section before 2026-08-07, it claimed these three for `v0.2.0` and `v0.2.0` does not
contain them.**

Two of the three **narrow what parses** and one **changes rendered output**, which is why
this is `0.3.0` rather than `0.2.1`.

### Breaking

- Two version specifiers written adjacently with no comma are rejected, as PEP 508 requires
  and as upstream does. `foo (>=1.0<2.0)` and `foo>=1.0<2.0` previously parsed.
  **They did not merely parse — they re-rendered with a comma the input never contained**,
  turning `urllib3 (>=1.26<2.0)` into `urllib3>=1.26,<2.0` and so fabricating a constraint
  boundary from malformed input. Measured over 2,804,135 distinct requirement strings in a
  production PyPI snapshot, 756 were affected. Arbitrary equality (`===`) is unchanged and
  still takes an opaque operand, which may contain operator characters.
- `Specifiers.Check` returns `true` for a specifier set holding no specifiers, where it
  previously returned `false` for every version. PEP 508 makes a requirement's version
  specifier optional and an omitted one accepts any version, which upstream spells as an
  empty `SpecifierSet` that contains everything — so "no constraint" means "all versions",
  not "no versions". The package was already inconsistent with itself here: an empty
  *conjunction* was vacuously true while zero *groups* was false.
  **This reverses the answer for a zero-value `Specifiers`**, so a consumer using one as a
  gate moves from rejecting everything to admitting everything. Note that no input string
  can produce such a value — every degenerate input errors — so only a deliberately
  constructed or zero-valued `Specifiers` is affected.
- A local version segment consisting entirely of ASCII digits normalizes as an integer,
  so `1.0+007` renders as `1.0+7` and `1.0+ubuntu-007` as `1.0+ubuntu.7`. PEP 440 says
  such a segment "should be considered an integer", and scopes its
  no-normalization carve-out to integers inside an *alphanumeric* segment — so
  `1.0+foo0100` is still left exactly as it is. **Ordering is unaffected**: those
  segments were already compared numerically, so `1.0+007` and `1.0+7` compared equal
  before and after. What changes is the rendered string, and therefore arbitrary
  equality: `===1.0+7` now matches `1.0+007`, as upstream does, where it previously
  did not.

### Notes

- `NOTICE` now credits the Python `pkginfo` package (MIT, Copyright (c) 2009 Agendaless
  Consulting, Inc. and Contributors) and `pypa/twine` (Apache-2.0), whose material
  `distribution/` ports. Neither was credited through `v0.2.0`. It also records that
  `pypa/packaging` is dual-licensed Apache-2.0 **or** two-clause BSD rather than
  Apache-2.0 only, and deletes a stale claim that no source from the cited projects was
  incorporated — false since `tags/` landed on 2026-07-08, and so false in every released
  version to date. **Redistributors of `v0.2.0` or earlier should take the `NOTICE` from
  this release.** No code changed.

## [0.2.0] - 2026-08-03

A conformance release. `requirement/`, `version/`, and the PEP 508 grammar are now
tested against tables ported from `pypa/packaging`'s `tests/test_requirements.py`
(upstream SHA `4eb0753`), and the divergences those tables revealed are fixed.

Several of those fixes **narrow what parses**, and one **changes rendered output**.
Read the Breaking section before upgrading — this is why the release is `0.2.0`
rather than `0.1.3`.

### Breaking

- `Requirement.String()` renders the marker separator as `"; "` when the requirement
  has no URL. It previously always rendered `" ; "`. The `" ; "` form is kept when a
  URL *is* present, because a bare `;` immediately after a URL is ambiguous — a URL
  may itself contain `;`. Consumers that compare, hash, cache, or persist rendered
  requirement strings will see different bytes for the same input.
- Arbitrary equality (`===`) accepts exactly one token. `=== lolwat` is valid and
  normalizes to `===lolwat`; `===any string here` is now rejected. Previously the
  whole operand was rejected regardless of shape.
- A `.*` prefix match is rejected on a post-release (for example `==1.2.3.post4.*`).
  Validation previously covered only dev and local releases.
- A trailing line break (`\n`, `\r`, or `\r\n`) in a requirement string is rejected.
  A trailing space or tab is still accepted.
- Malformed quoted strings in environment markers are rejected: a trailing unpaired
  backslash (`os_name == "C:\"`) and a truncated `\x` escape (`"\x"`). Valid Python
  escapes still parse, including a doubled backslash immediately before an `x`
  (`"C:\\xyz"`).
- Local version labels now normalize their `-` and `_` separators to `.`, as PEP 440
  requires. `1.0+abc-abc` previously stayed verbatim; it now renders as `1.0+abc.abc`
  and compares equal to it. **This also changes ordering**, and fixes a wrong answer:
  a label was compared as a single alphabetic segment, so `1.0+ubuntu-2` sorted
  *above* `1.0+ubuntu-10`. It now sorts below, matching upstream. Consumers that
  persist or compare rendered versions, or that rely on the previous sort order of
  dash- or underscore-separated local labels, will see a difference.

### Added

- `name()` — an empty parenthesized specifier group — is valid, and means "no version
  constraint".
- Conformance tables ported from `pypa/packaging` for PEP 508 requirements and grammar,
  including an invariant that a specifier string can never yield more specifiers than
  it contains operators.
- A vertical tab is accepted as surrounding whitespace around a version, matching
  upstream. Go's `\s` omits `\v` where Python's includes it, so `"1.0\v"` was
  previously rejected.
- Property-based tests (`pgregory.net/rapid`) adapted from upstream's Hypothesis
  suite. This is a test-only dependency and does not enter the module's non-test
  import graph.

### Fixed

- The PEP 440 operator alternation is built in a deterministic, longest-first order.
  It was previously assembled by ranging a Go map, so the compiled pattern varied from
  process to process. Because Go's `regexp` is leftmost-**first** rather than
  leftmost-longest, an operator that is a prefix of another one could win the match.

### Notes

- The trailing-line-break rule matches upstream's current source, not the released
  `packaging` 26.2. Upstream changed its end-of-input rule from `$` to `\Z` after 26.2;
  Python's `$` matches *before* a trailing newline, so 26.2 still accepts `"name>=1\n"`.
  Comparing this module against a `pip install packaging` will show a difference that
  is upstream's version skew, not a divergence here.
- Full Python string-escape decoding is deliberately not implemented. Upstream gets it
  from `ast.literal_eval`; this module validates only the two malformed forms upstream's
  tests assert, and does not decode escapes.
- The operator-less specifier `"2.0"` is still accepted. Tightening it is behavior-
  narrowing and is tracked in rstudio/package-manager#18634.

## [0.1.2] - 2026-07-31

### Fixed

- `version/`: PEP 440 pre-release spellings are ordered longest-first in the compiled
  pattern, so a specifier like `==1.0alpha1` no longer silently matches nothing
  (rstudio/package-manager#19369).

## [0.1.1] - 2026-07-23

### Fixed

- `license/`: the SPDX expression tokenizer decodes runes rather than bytes, so
  multi-byte whitespace separators such as `NBSP` no longer prevent an expression from
  being split.
- `license/`: `GNU Lesser General Public License v3 (LGPLv3)` maps to `LGPL-3.0-only`
  rather than `LGPL-3.0-or-later` — a separate `LGPLv3+` classifier denotes or-later.
- `license/`: the versionless `GNU General Public License (GPL)` and
  `GNU Library or Lesser General Public License (LGPL)` classifiers no longer fabricate
  a version the metadata does not declare, and derive to `Unknown`.

  All three change license-derivation output (rstudio/package-manager#19135).

## [0.1.0] - 2026-07-23

Initial release. One module, one package per PEP concern:

- `version/` — PEP 440 versions and specifiers (migrated from `rstudio/go-pep440-version`).
- `requirement/` — PEP 508 dependency specifiers.
- `marker/` — PEP 508 environment markers and evaluation.
- `extras/` — PEP 685 extra-name normalization.
- `reqtxt/` — pip `requirements.txt` parsing, flattening, and round-trippable rendering.
- `distribution/` — METADATA and wheel parsing (migrated from
  `rstudio/python-distribution-parser`).
- `wheelname/` — PEP 427 wheel filename to name/version/build/tags.
- `tags/` — PEP 425/600/656 compatibility tags, target-parameterized with no host
  detection.
- `license/` — PyPI classifier standardization, SPDX expression parsing, and top-level
  license derivation.

[unreleased]: https://github.com/posit-dev/go-python-packaging/compare/v0.14.0...HEAD
[0.14.0]: https://github.com/posit-dev/go-python-packaging/compare/v0.13.0...HEAD
[0.13.0]: https://github.com/posit-dev/go-python-packaging/compare/v0.12.0...v0.13.0
[0.12.0]: https://github.com/posit-dev/go-python-packaging/compare/v0.11.0...v0.12.0
[0.11.0]: https://github.com/posit-dev/go-python-packaging/compare/v0.10.0...v0.11.0
[0.10.0]: https://github.com/posit-dev/go-python-packaging/compare/v0.9.0...v0.10.0
[0.9.0]: https://github.com/posit-dev/go-python-packaging/compare/v0.8.0...v0.9.0
[0.8.0]: https://github.com/posit-dev/go-python-packaging/compare/v0.7.0...v0.8.0
[0.7.0]: https://github.com/posit-dev/go-python-packaging/compare/v0.6.0...v0.7.0
[0.6.0]: https://github.com/posit-dev/go-python-packaging/compare/v0.5.0...v0.6.0
[0.5.0]: https://github.com/posit-dev/go-python-packaging/compare/v0.4.0...v0.5.0
[0.4.0]: https://github.com/posit-dev/go-python-packaging/compare/v0.3.1...v0.4.0
[0.3.1]: https://github.com/posit-dev/go-python-packaging/compare/v0.3.0...v0.3.1
[0.3.0]: https://github.com/posit-dev/go-python-packaging/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/posit-dev/go-python-packaging/compare/v0.1.2...v0.2.0
[0.1.2]: https://github.com/posit-dev/go-python-packaging/compare/v0.1.1...v0.1.2
[0.1.1]: https://github.com/posit-dev/go-python-packaging/compare/v0.1.0...v0.1.1
[0.1.0]: https://github.com/posit-dev/go-python-packaging/releases/tag/v0.1.0
