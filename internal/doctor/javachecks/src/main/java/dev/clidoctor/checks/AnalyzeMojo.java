package dev.clidoctor.checks;

import java.io.File;
import java.io.IOException;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.List;
import net.sourceforge.pmd.PMDConfiguration;
import net.sourceforge.pmd.PmdAnalysis;
import net.sourceforge.pmd.reporting.RuleViolation;
import org.apache.maven.plugin.AbstractMojo;
import org.apache.maven.plugin.MojoExecutionException;
import org.apache.maven.plugins.annotations.Mojo;
import org.apache.maven.plugins.annotations.Parameter;
import org.apache.maven.plugins.annotations.ResolutionScope;
import org.apache.maven.project.MavenProject;

/** Checks selected production sources with their Maven compile classpath. */
@Mojo(name = "analyze", requiresDependencyResolution = ResolutionScope.COMPILE, threadSafe = true)
public final class AnalyzeMojo extends AbstractMojo {
    @Parameter(defaultValue = "${project}", readonly = true, required = true)
    private MavenProject project;
    @Parameter(property = "cliDoctor.check", defaultValue = "all")
    private String check;
    @Parameter(property = "cliDoctor.reports", required = true)
    private File reports;

    @Override
    public void execute() throws MojoExecutionException {
        var findings = new ArrayList<Diagnostic>();
        int count = 0;
        String error = null;
        String module = project.getGroupId() + ":" + project.getArtifactId();
        try {
            var files = ProductionSources.files(project);
            count = files.size();
            if (count > 0) scan(files, module, findings);
        } catch (Exception e) {
            error = ScanReport.reason(e);
        }
        new ScanReport(1, "analyze", project.getId(), count, findings, error).write(reports);
    }

    private void scan(List<Path> files, String module, List<Diagnostic> findings) throws Exception {
        var config = new PMDConfiguration();
        config.setIgnoreIncrementalAnalysis(true);
        config.setThreads(1);
        config.setSourceEncoding(ProductionSources.encoding(project));
        var classpath = new ArrayList<String>();
        classpath.add(Path.of(System.getProperty("java.home"), "lib", "jrt-fs.jar").toString());
        project.getCompileClasspathElements().stream().filter(p -> Files.exists(Path.of(p))).forEach(classpath::add);
        config.setAuxClasspath(String.join(File.pathSeparator, classpath));
        try (var analysis = PmdAnalysis.create(config)) {
            var loader = analysis.newRuleSetLoader().loadResourcesWith(getClass().getClassLoader());
            var selected = switch (check) {
                case "all" -> List.of("bugs", "smells");
                case "bugs", "smells" -> List.of(check);
                default -> throw new IllegalArgumentException("Unknown source check " + check);
            };
            for (var group : selected) {
                analysis.addRuleSet(loader.loadFromResource("cli-doctor-" + group + ".xml"));
            }
            files.forEach(analysis.files()::addFile);
            var report = analysis.performAnalysisAndCollectReport();
            var linesByFile = new HashMap<Path, List<String>>();
            for (var violation : report.getViolations()) {
                var path = Path.of(violation.getFileId().getAbsolutePath());
                if (!linesByFile.containsKey(path)) linesByFile.put(path, Files.readAllLines(path, config.getSourceEncoding()));
                findings.add(diagnostic(module, path, violation, linesByFile.get(path)));
            }
            if (!report.getProcessingErrors().isEmpty()) {
                var first = report.getProcessingErrors().get(0);
                throw new IOException(first.getFileId() + ": " + first.getMsg());
            }
            if (!report.getConfigurationErrors().isEmpty() || analysis.getReporter().numErrors() > 0) {
                throw new IOException("PMD could not complete the configured analysis");
            }
        }
    }

    private Diagnostic diagnostic(String module, Path path, RuleViolation v, List<String> lines) {
        var rule = v.getRule().getName();
        var group = switch (rule) {
            case "BrokenNullCheck", "ReturnFromFinallyBlock", "ComparisonWithNaN" -> "bugs";
            default -> "smells";
        };
        var why = switch (rule) {
            case "BrokenNullCheck" -> "Short-circuit evaluation reaches this dereference when the value is null.";
            case "ReturnFromFinallyBlock" -> "A return in finally replaces the pending return value or suppresses an exception.";
            case "ComparisonWithNaN" -> "NaN is unequal to every value, including itself. Equality and ordering comparisons with NaN are false, and inequality is true.";
            case "EmptyCatchBlock" -> "This catch block swallows the exception without handling it.";
            default -> v.getDescription();
        };
        var fix = switch (rule) {
            case "BrokenNullCheck" -> "Reorder the condition or change its operator so null short-circuits before the dereference.";
            case "ReturnFromFinallyBlock" -> "Keep cleanup in finally and move the return into normal control flow.";
            case "ComparisonWithNaN" -> "Use Double.isNaN or Float.isNaN when testing for NaN. Check which result the surrounding branch should handle.";
            case "EmptyCatchBlock" -> "Handle the failure, propagate it, or document why this particular exception can be ignored.";
            case "PreserveStackTrace" -> "Pass the caught exception as the cause when wrapping it, or rethrow the original exception.";
            case "CognitiveComplexity" -> "Simplify nested decisions with guard clauses or extract a decision that has a clear responsibility.";
            default -> throw new IllegalStateException("Unknown production rule " + rule);
        };
        int line = v.getBeginLine();
        String source = null;
        if (line > 0 && line <= lines.size()) {
            int end = rule.equals("CognitiveComplexity") ? line : Math.min(v.getEndLine(), line + 4);
            source = String.join("\n", lines.subList(line - 1, Math.min(lines.size(), Math.max(line, end)))).strip();
        }
        return new Diagnostic(group, rule, group.equals("bugs") ? "error" : "warning", module, path.toString(),
                line, v.getBeginColumn(), source, why, fix);
    }
}
