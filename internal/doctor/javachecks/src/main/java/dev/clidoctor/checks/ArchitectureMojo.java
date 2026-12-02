package dev.clidoctor.checks;

import java.io.File;
import java.util.ArrayList;
import org.apache.maven.execution.MavenSession;
import org.apache.maven.plugin.AbstractMojo;
import org.apache.maven.plugin.MojoExecutionException;
import org.apache.maven.plugins.annotations.Mojo;
import org.apache.maven.plugins.annotations.Parameter;

/** Checks dependencies across compiled production packages in the selected reactor. */
@Mojo(name = "architecture", aggregator = true, threadSafe = true)
public final class ArchitectureMojo extends AbstractMojo {
    @Parameter(defaultValue = "${session}", readonly = true, required = true)
    private MavenSession session;
    @Parameter(property = "cliDoctor.root", required = true)
    private File root;
    @Parameter(property = "cliDoctor.reports", required = true)
    private File reports;

    @Override
    public void execute() throws MojoExecutionException {
        var findings = new ArrayList<Diagnostic>();
        int count = 0;
        String error = null;
        try {
            count = Architecture.scan(session.getProjects(), root.toPath(), findings);
        } catch (Exception e) {
            error = ScanReport.reason(e);
        }
        new ScanReport(1, "architecture", "Maven reactor", count, findings, error).write(reports);
    }
}
