# Extraction test corpus

A small synthetic corpus that the Go server's extraction test reads, so a
change to the extraction pipeline — a downmark bump, a reader edit, a new
format — shows what it broke instead of being discovered by a reader who
cannot find a document they know is there.

```sh
cd server-go && go test -run TestCorpus -v ./internal/extract
```

## What it runs

`TestCorpus` (`server-go/internal/extract/corpus_test.go`) copies `corpus/`
into a throwaway knowledge base and runs the extractor over it as a
deployment does, with OCR on, into an extract cache. Each file's index text
(the cache entry with its provenance line taken off, or the file itself for
plain text) must hold what `expectations.json` says.

## Why properties instead of golden files

`expectations.json` says what must remain true of each file's indexed text —
the content is there, and the structure survived — rather than pinning exact
bytes. Converter output legitimately shifts between downmark releases
(table padding, a heading level, spacing); golden files would churn on every
bump and train everyone to re-bless them unread. `absent` entries pin
regressions we have already had.

The fixtures carry unmistakable markers (`VELOCITY-INLET-7734`,
`SCANNED BODY 7742`) so an assertion failure names the missing content
rather than reporting a diff of prose.

## Coverage

| Fixture | Guards |
|---|---|
| `docs/handbook.docx` | Headings and tables survive (the flat-text readers destroyed both) |
| `docs/quarterly.xlsx` | Per-sheet headings, cells as a Markdown table |
| `docs/kickoff.pptx` | Slide boundaries, slide tables, speaker notes |
| `docs/report.pdf` | Typeset PDF text, both pages, and that OCR did **not** run on it |
| `scans/invoice-scan.pdf` | A pure scan is OCR'd and the OCR text is marked |
| `scans/form-mixed.pdf` | A scanned body under a typed header is still OCR'd — the `thin` policy |
| `images/diagram.png` | Text inside an image reaches the index |
| `notes/*` | Markdown, CSV, YAML, JSON and source files keep flowing through untouched |
| `broken/truncated.docx` | An unreadable file is logged and counted, never fatal, and indexes nothing |

The test also checks that a second pass, whole or of one folder, reuses the
cache instead of reconverting. Provenance (an entry from another downmark
version is converted again) is `TestDownmarkEntryAndReuse` beside it, and
indexing a folder through the server's API is in `internal/index`.

**Known gap:** there is no `.doc` fixture, so a downmark regression there
would index those files as nothing at all, silently. Generating a Word 97
compound-binary file by hand is a large piece of work for one fixture;
until there is one, `.doc` rides on downmark's own test suite.

The scans and the image are checked only where tesseract is installed (CI
installs it); without it the test says so and checks the rest.

## Regenerating the fixtures

```sh
python3 testdata/make-corpus.py     # needs poppler (pdftoppm) for the scans
```

Every fixture is synthesised: the corpus carries no third-party licence, the
whole thing is ~75 KiB, and generation is deterministic (fixed zip
timestamps, no PDF `/CreationDate`), so regenerating without a content
change leaves the bytes identical and git sees nothing.

The OOXML files are written as minimal parts by hand rather than through
python-docx and friends — those libraries were removed from this project,
and a fixture generator is not a reason to bring them back.
