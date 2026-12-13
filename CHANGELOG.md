# Changelog

All notable changes to vortex-go are documented here.

## [Unreleased]

## [0.2.0] - 2026-12-13

### Fixes
- Scanning without the `encoding` package imported returned a nil
  pointer panic in `decodeSimpleColumnChunk` (issue #1). `File.Scan` and
  every decode path now return `vortex.ErrNoDecoders`, which names the
  missing `import _ "github.com/LaurieRhodes/vortex-go/encoding"`.

### Interoperability fixes
- The VarBinView decoder accepts the Rust reference's buffer order (data
  buffers, then views) as well as vortex-go's historical order (views
  first). Rust- and Python-written files with strings longer than 12
  bytes in a plain VarBinView array previously misread.
- New `vortex.ext` decoder for extension arrays wrapped around their
  storage, as the Rust reference writes them.
- `writer.Options.ReferenceLayout` writes both in the reference layout
  (VarBinView views last, extension columns wrapped in `vortex.ext`).
  Without it, Python's vortex package and DuckDB reject files with long
  strings ("Expected views buffer length ...") or extension columns
  ("Cannot convert DType ... into PType"). It is off by default because
  earlier vortex-go versions cannot read files written with it.
- DuckDB's vortex extension (1.4.x) cannot read the current pcodec
  format; disable `EnablePcodec` for files meant for DuckDB.

### Writer and encodings
- Nullable primitive and bool arrays are written with validity.
- A database-wide shared dictionary for string columns.
- Extension DType write support, with storage resolution at decode
  dispatch.
- Dictionary structure exposed to callers, with decoded dictionary values
  cached per scan; `encoding.StringValuesArena` allocates once per array
  for flat strings.
- Zero-copy typed views over canonical primitive buffers.

### Performance
- Table-driven FastLanes unpack, 3.4x faster.
- pcodec pre-allocates chunk output and pools page scratch buffers.
- Coalesced segment prefetch in `Scan()`, with the up-front prefetch
  capped at 16 MB.

## [0.1.0] - 2026-02-27

### Core Library
- Native Go reader for the Vortex columnar file format
- 25 encoding decoders: Primitive, Bool, VarBinView, Dict, Chunked, Constant,
  Masked, Null, Sparse, Struct, Sequence, RunEnd, ZigZag, ByteBool,
  ALP, ALP-RD, DateTimeParts, DecimalByteParts, FSST, Zstd,
  FastLanes BitPacking, FastLanes FoR, FastLanes Delta, FastLanes RLE, Pcodec
- Scan API with column projection and row limits
- Zone map pruning with declarative filter predicates (GTE, LTE, EQ, NEQ, GT, LT)
- Compressed writer with automatic encoding selection:
  - Integers: FoR + BitPacking, Pcodec, or Primitive
  - Floats: Pcodec or Primitive
  - Strings: Dict encoding (with FoR+BitPacked codes) or VarBinView
  - Booleans: bit-packed Bool
  - Zone map statistics for all numeric columns
- Pcodec compression: full Go implementation (baseline + multi-bin ANS entropy coding)
- LZ4 and Zstd segment decompression

### CLI Tools
- `vtxinfo` — inspect Vortex file structure, schema, encodings, statistics
- `vtxconvert` — convert Parquet files to Vortex format

### Cross-Compatibility
- Go ↔ Rust: verified bidirectional read (Go-written files readable by Rust and vice versa)
- Go ↔ Python: verified via vortex-data library (48 checks)
- Go ↔ DuckDB: verified via PyArrow bridge (full SQL queries on Vortex data)

### Testing
- 91 Go unit tests across 6 packages
- 13 Rust-generated reference files covering all major encoding patterns
- Integration tests: Parquet round-trip, multi-chunk, cross-compat
- Performance benchmarks: Vortex vs Parquet, Go vs Rust reader

### Performance (1M rows, 7 columns)
- 58% smaller than Parquet
- 5× faster full scan than Parquet
- 12× faster projected scan (2/7 columns) than Parquet
- 25M rows/s scan throughput
- 8.5× faster filtered scan via zone map pruning (100K rows, 90% pruned)
- Go reader achieves 130M rows/s on 3-column workload (vs Rust at 846M rows/s)
