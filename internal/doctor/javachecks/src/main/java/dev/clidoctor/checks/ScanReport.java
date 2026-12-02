package dev.clidoctor.checks;

import com.google.gson.Gson;
import java.io.File;
import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.util.List;
import java.util.UUID;
import org.apache.maven.plugin.MojoExecutionException;

record ScanReport(int schemaVersion, String stage, String module, int filesScanned, List<Diagnostic> findings, String error) {
    void write(File directory) throws MojoExecutionException {
        try {
            var id = UUID.nameUUIDFromBytes(module.getBytes(StandardCharsets.UTF_8));
            var path = directory.toPath().resolve(stage + "-" + id + ".json");
            Files.writeString(path, new Gson().toJson(this));
        } catch (IOException e) {
            throw new MojoExecutionException("Could not save Java Doctor " + stage + " results", e);
        }
    }

    static String reason(Exception e) {
        return e.getMessage() == null ? e.getClass().getSimpleName() : e.getMessage();
    }
}
