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

Use **↑ ↓** to highlight a project and **Enter** to choose it. In a monorepo, press **/** and type part of a path or language, such as `web` or `java`. Select all checks or a specific check. A project with one check starts immediately.

![CLI Doctor running a JUnit check, opening a rule, and inspecting the flagged assertion](docs/terminal.gif)

Results group findings by rule. Open a rule with **Enter**, then use **← →** to visit its locations. Each location shows the flagged code, explanation, and suggested fix when the checker supplies them. The footer lists the actions for the current screen.

| Key | Action |
| --- | --- |
| **↑ ↓** | Move through a list or scroll a finding |
| **Esc** | Go back, clear a filter, or cancel a running check |
| **n** | Read scan notes or the reason a check could not finish |
| **f** | Preview a request for the current finding. Press **Enter** to send it to the installed Cursor CLI. |
| **r** | Rerun the same checks from the results screen |
| **q** | Quit and leave the last scan summary in the terminal |

After Cursor returns, use `git diff` to review edits and rerun the checks.

| Command | What it checks | Project requirements |
| --- | --- | --- |
| `java-doctor` | Production Java bugs, code smells, package architecture, compilation, and JUnit tests. | JDK 17+ compatible with your project and Maven 3.9.9+ or its wrapper |
| `typescript-doctor` | The project’s TypeScript types and configured ESLint rules. Select one with `types` or `lint`. | Node.js and the project’s installed compiler or linter |
| `rust-doctor` | Clippy diagnostics across Cargo targets. At a workspace root it includes every member. | Cargo and Clippy |

The TypeScript doctor runs configured checks without emitting build outputs. A composite project that needs referenced build outputs reports an incomplete types check. Rust uses the project’s Cargo configuration and normal build cache.

## Java checks

In the picker, choose your Maven project and select **All checks** or one row below. From a shell or agent, pass its command ID to `java-doctor`.

| Picker row | Command ID | What you get |
| --- | --- | --- |
| Common Java bugs | `bugs` | Broken short-circuit null checks, comparisons with NaN, and returns from `finally` that can hide an exception or replace a result. |
| Production code smells | `smells` | Empty catch blocks, exceptions wrapped without their cause, and methods or constructors with cognitive complexity of 15 or more. Complexity findings include the measured value and threshold. |
| Package cycles and boundaries | `architecture` | One example cycle per group of mutually dependent production packages, with the class dependencies along the path. Also checks any forbidden dependencies you configure. |
| Java compilation | `source` | Compiler errors in production code. |
| JUnit test checks | `junit` | Findings from the bundled [JUnit Doctor scanner](https://github.com/devbellator/junit-doctor/tree/40de705f291c4e4be5c480ef054df141d9b505b0). |

The Java doctor uses your Maven wrapper or local Maven and downloads scanner dependencies into the normal Maven cache on first use. It compiles the selected Maven modules so PMD can resolve types from libraries and sibling modules. PMD respects the production source roots and compiler includes and excludes. If compilation fails, the doctor recovers the source findings it can. The architecture check reads direct dependencies from production bytecode. These checks skip test sources and generated sources in Maven build directories. For a dependency recorded only in a class signature, the finding identifies the classes and file. A line and source excerpt appear when the bytecode provides a line number.

Package cycles work out of the box. To enforce a project boundary as well, place `.cli-doctor.json` beside the `pom.xml` you select. This example flags dependencies from a `domain` package or its descendants to a `web` package or its descendants. The patterns use [ArchUnit’s package syntax](https://www.archunit.org/userguide/html/000_Index.html#_package_dependency_checks).

```json
{
  "java": {
    "architecture": {
      "forbiddenDependencies": [
        { "from": "..domain..", "to": "..web.." }
      ]
    }
  }
}
```

## Use from an agent

Call the doctor directly when you know the project. Each command writes one JSON document to stdout, including when an agent allocates a terminal.

```sh
java-doctor bugs --json
java-doctor smells --json
java-doctor architecture --json
java-doctor --json
typescript-doctor types --json
rust-doctor clippy --json
```

Use `--dir PATH` to target a specific package from a monorepo. For example, `cli-doctor java junit --dir apps/api --json` is equivalent to `java-doctor junit --dir apps/api --json`. To discover supported checks, project roots, and missing prerequisites, run `cli-doctor list --json`.

Reports include `schemaVersion`, `doctor`, `root`, `status`, and a flat `findings` array. Each finding has a `check`, `rule`, `severity`, and `message`. Source diagnostics can also provide `file`, one-based `line` and `column`, `source`, and `suggestedFix`. Resolve relative paths against the report’s `root`.

For plain text, add `--no-interactive`. Piped commands, CI jobs with `CI=true`, and `TERM=dumb` use plain text automatically. Set `NO_COLOR=1` for a monochrome picker.

| Exit | Status | Meaning |
| --- | --- | --- |
| 0 | `clean` | The applicable checks completed with zero findings. |
| 1 | `findings` | The doctor found issues to review. |
| 2 | `incomplete` | Read `error` and `notes` for the unavailable check, ambiguous project, or missing prerequisite. The report retains any findings already collected. |

## Development

Use Go 1.26 or newer to build from source and run `go test ./...`. Set `CLI_DOCTOR_TEST_MAVEN=1` to include the Java integration test, which creates a temporary multi-module project. Set `CLI_DOCTOR_TEST_NODE_MODULES` to an absolute path to a `node_modules` directory containing TypeScript and ESLint to include the TypeScript integration tests.

After changing the production Java scanner, rebuild the JAR embedded in the Go binary before running the tests.

```sh
mvn -f internal/doctor/javachecks/pom.xml clean package
cp internal/doctor/javachecks/target/java-checks-maven-plugin-0.1.0.jar internal/doctor/javachecks/
```
