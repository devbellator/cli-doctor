# CLI Doctor

Check Java, TypeScript, and Rust projects from one terminal command. Pick a project to inspect, or call a doctor directly from an agent or CI job.

## Install

Run this once on macOS or Linux with an ARM64 or x86-64 processor.

```sh
curl -fsSL https://github.com/devbellator/cli-doctor/releases/latest/download/install.sh | sh
```

The installer verifies the release checksum and installs all four commands. Run it again to upgrade. If it prints a PATH instruction, add that line to your shell profile.

## Run

Open your project directory and run the picker.

```sh
cli-doctor
```

Choose the number beside your project and press Enter. Each finding shows its location, rule, and explanation, along with the source and suggested fix when available. Press **Enter** for the next finding or **f** to send the displayed finding to an installed Cursor CLI. Review any edits with `git diff` and rerun the doctor.

| Command | What it checks | Project requirements |
| --- | --- | --- |
| `java-doctor` | Maven compilation and JUnit test sources. Use `java-doctor source` for production compilation or `java-doctor junit` for the JUnit scan. | JDK 17+ compatible with your project and Maven 3.9.9+ or its wrapper |
| `typescript-doctor` | The project’s TypeScript types and configured ESLint rules. Select one with `types` or `lint`. | Node.js and the project’s installed compiler or linter |
| `rust-doctor` | Clippy diagnostics across Cargo targets. At a workspace root it includes every member. | Cargo and Clippy |

The Java doctor bundles the Maven scanner from [JUnit Doctor](https://github.com/devbellator/junit-doctor/tree/40de705f291c4e4be5c480ef054df141d9b505b0). Maven compiles the project and uses the local Maven cache. The TypeScript doctor runs configured checks without emitting build outputs. A composite project that needs referenced build outputs reports an incomplete types check. Rust uses the project’s Cargo configuration and normal build cache.

## Use from an agent

Call the doctor directly when you know the project. Each of these commands prints one JSON document and never opens a picker.

```sh
java-doctor junit --json
typescript-doctor types --json
rust-doctor clippy --json
```

Use `--dir PATH` to target a specific package from a monorepo. For example, `cli-doctor java junit --dir apps/api --json` is equivalent to `java-doctor junit --dir apps/api --json`. To discover supported checks, project roots, and missing prerequisites, run `cli-doctor list --json`.

Reports include `schemaVersion`, `doctor`, `root`, `status`, and `findings`. Each finding has a `check`, `rule`, `severity`, and `message`. Source diagnostics can also provide `file`, one-based `line` and `column`, `source`, and `suggestedFix`. Resolve relative paths against the report’s `root`.

| Exit | Status | Meaning |
| --- | --- | --- |
| 0 | `clean` | The applicable checks completed with zero findings. |
| 1 | `findings` | The doctor found issues to review. |
| 2 | `incomplete` | Read `error` and `notes` for the unavailable check, ambiguous project, or missing prerequisite. The report retains any findings already collected. |

## Development

Use Go 1.22 or newer and run `go test ./...`. To include the TypeScript integration tests, set `CLI_DOCTOR_TEST_NODE_MODULES` to an absolute path to a `node_modules` directory containing TypeScript and ESLint. The release was tested with TypeScript 5.9.3 and ESLint 10.16.0.
