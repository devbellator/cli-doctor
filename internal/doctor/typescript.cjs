const fs = require("node:fs");
const path = require("node:path");
const { createRequire } = require("node:module");

const [root, check] = process.argv.slice(1);
const projectRequire = createRequire(path.join(root, "package.json"));
const result = { findings: [], notes: [], requirements: [] };
const writeResult = process.stdout.write.bind(process.stdout);
process.stdout.write = (...args) => process.stderr.write(...args);
const flatConfigs = ["eslint.config.js", "eslint.config.mjs", "eslint.config.cjs", "eslint.config.ts", "eslint.config.mts", "eslint.config.cts"];
const legacyConfigs = [".eslintrc", ".eslintrc.js", ".eslintrc.cjs", ".eslintrc.json", ".eslintrc.yaml", ".eslintrc.yml"];
const has = name => fs.existsSync(path.join(root, name));
function findLintConfig() {
  for (let dir = root; ; dir = path.dirname(dir)) {
    const flat = flatConfigs.find(name => fs.existsSync(path.join(dir, name)));
    if (flat) return { dir, flat: path.join(dir, flat) };
    let legacy = legacyConfigs.find(name => fs.existsSync(path.join(dir, name)));
    const packageFile = path.join(dir, "package.json");
    if (!legacy && fs.existsSync(packageFile)) {
      const pkg = JSON.parse(fs.readFileSync(packageFile, "utf8"));
      if (pkg.eslintConfig) legacy = "package.json";
    }
    if (legacy) return { dir, legacy: path.join(dir, legacy) };
    if (fs.existsSync(path.join(dir, ".git")) || path.dirname(dir) === dir) return {};
  }
}
const lintConfig = findLintConfig();
const flatConfig = lintConfig.flat;
const legacyConfig = lintConfig.legacy;
const hasTypes = has("tsconfig.json");
const hasLint = Boolean(flatConfig || legacyConfig);

function dependency(name) {
  try {
    return projectRequire(name);
  } catch (error) {
    throw new Error(`Cannot load project dependency ${name}. Install this project's dependencies. ${error.message}`);
  }
}

const sourceLines = new Map();

function location(file, line, column, content) {
  if (!file) return { File: "", Line: 0, Column: 0, Source: "" };
  let source = "";
  try {
    if (!sourceLines.has(file)) sourceLines.set(file, (content ?? fs.readFileSync(file, "utf8")).split(/\r?\n/));
    source = sourceLines.get(file)[Math.max(0, line - 1)] ?? "";
  } catch {}
  return { File: path.relative(root, file).split(path.sep).join("/"), Line: line, Column: column, Source: source };
}

function typeFinding(ts, diagnostic, config) {
  const point = diagnostic.file && diagnostic.start !== undefined
    ? diagnostic.file.getLineAndCharacterOfPosition(diagnostic.start)
    : undefined;
  return {
    Check: "types", Rule: `TS${diagnostic.code}`,
    Severity: diagnostic.category === ts.DiagnosticCategory.Error ? "error" : "warning",
    ...location(diagnostic.file?.fileName ?? config, point ? point.line + 1 : 0, point ? point.character + 1 : 0, diagnostic.file?.text),
    Message: ts.flattenDiagnosticMessageText(diagnostic.messageText, "\n"),
    SuggestedFix: "Correct the highlighted code or compiler configuration according to this TypeScript diagnostic, then rerun the types check.",
  };
}

function types() {
  if (!hasTypes) throw new Error("No tsconfig.json found. Run the types doctor in a configured TypeScript project.");
  const ts = dependency("typescript");
  const visited = new Set();
  let checkedFiles = 0;
  function visit(config) {
    config = path.resolve(config);
    if (visited.has(config)) return;
    visited.add(config);
    const read = ts.readConfigFile(config, ts.sys.readFile);
    if (read.error) {
      result.findings.push(typeFinding(ts, read.error, config));
      return;
    }
    const parsed = ts.parseJsonConfigFileContent(read.config, ts.sys, path.dirname(config), undefined, config);
    result.findings.push(...parsed.errors.map(d => typeFinding(ts, d, config)));
    if (parsed.errors.length) return;
    for (const reference of parsed.projectReferences ?? []) visit(ts.resolveProjectReferencePath(reference));
    if (parsed.fileNames.length === 0) return;
    if (parsed.projectReferences?.length) {
      throw new Error(`Cannot check ${path.relative(root, config)} without emitting its referenced project outputs. Run each standalone project separately. Solution configurations referencing independent projects are supported.`);
    }
    checkedFiles += parsed.fileNames.length;
    const program = ts.createProgram({
      rootNames: parsed.fileNames,
      options: { ...parsed.options, noEmit: true },
    });
    result.findings.push(...ts.getPreEmitDiagnostics(program).map(d => typeFinding(ts, d, config)));
  }
  visit(path.join(root, "tsconfig.json"));
  if (checkedFiles === 0) throw new Error("TypeScript checked zero source files. Add source files to tsconfig.json or reference a configured project containing source files.");
}

async function lint() {
  if (!hasLint) throw new Error("No ESLint configuration found. Add the project's ESLint configuration before running the lint doctor.");
  const eslint = dependency("eslint");
  let ESLint = eslint.ESLint;
  if (!flatConfig) {
    ESLint = dependency("eslint/use-at-your-own-risk").LegacyESLint;
    if (!ESLint) throw new Error("This ESLint version cannot load legacy .eslintrc configuration. Migrate the project to eslint.config.js.");
  }
  const engine = new ESLint({
    cwd: lintConfig.dir, fix: false, cache: false,
    ...(flatConfig ? { overrideConfigFile: flatConfig } : {}),
  });
  const reports = await engine.lintFiles([root]);
  let tsFiles = 0;
  for (const report of reports) {
    if (!/\.[cm]?tsx?$/.test(report.filePath)) continue;
    tsFiles++;
    const content = report.source ?? fs.readFileSync(report.filePath, "utf8");
    for (const message of report.messages) {
      const advice = [];
      if (message.fix) {
        advice.push(`Replace ${JSON.stringify(content.slice(...message.fix.range))} with ${JSON.stringify(message.fix.text)}.`);
      }
      for (const suggestion of message.suggestions ?? []) advice.push(suggestion.desc);
      result.findings.push({
        Check: "lint", Rule: message.ruleId ?? "eslint/parse-error",
        Severity: message.severity === 2 ? "error" : "warning",
        ...location(report.filePath, message.line ?? 0, message.column ?? 0, content),
        Message: message.message,
        SuggestedFix: advice.join("\n") || "Review the project's ESLint rule and correct the highlighted code, then rerun the lint check.",
      });
    }
  }
  if (tsFiles === 0) throw new Error("ESLint checked zero TypeScript files. Configure a TypeScript file pattern and parser in the project's ESLint configuration.");
}

async function main() {
  if (check === "requirements") {
    if (!hasTypes && !hasLint) result.requirements.push("Add tsconfig.json or an ESLint configuration for TypeScript");
    for (const name of [hasTypes && "typescript", hasLint && "eslint"].filter(Boolean)) {
      try { projectRequire.resolve(name); }
      catch { result.requirements.push(`Install project dependency ${name}`); }
    }
    return;
  }
  const errors = [];
  const tasks = check === "default" ? [hasTypes && "types", hasLint && "lint"].filter(Boolean) : [check];
  if (!tasks.length) throw new Error("No TypeScript or ESLint configuration found in this project.");
  if (check === "default" && !hasTypes) result.notes.push("Types check skipped because tsconfig.json is absent.");
  if (check === "default" && !hasLint) result.notes.push("Lint check skipped because ESLint configuration is absent.");
  for (const task of tasks) {
    try { await (task === "types" ? types() : lint()); }
    catch (error) { errors.push(`${task}: ${error.message}`); }
  }
  if (errors.length) result.error = errors.join("\n");
}

main().catch(error => { result.error = error.message; }).finally(() => {
  writeResult(JSON.stringify(result) + "\n");
  if (result.error) process.exitCode = 2;
});
