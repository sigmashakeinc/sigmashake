# shared/desktop-views

Setup and wizard views for SigmaShake Desktop. The Linux, macOS and Windows hosts bundle them (`bun run bundle:views`).

## Tests

```sh
bun test shared/desktop-views/
```

## Coverage of setup/index.ts and wizard/index.ts

The tests import each view many times (`index.ts?tag`). Each import mounts the view and keeps state.
`bun test --coverage` keeps only the last instance of a file, so it shows about 34% (setup) and 21% (wizard).
Do not use that number. Use this command:

```sh
bun shared/desktop-views/scripts/measure-coverage.ts
```

The script runs the setup and wizard tests with `scripts/coverage-split.preload.ts`. That file gives each
instance its own copy. The script then merges the instances and prints the lines and the functions of both
files. It exits with a code other than 0 when a test fails or when a value is below 90 (`--min=<n>` changes the limit).
The function value is an estimate: a function counts as covered when its first body line ran in any instance.
