package dev.clidoctor.checks;

import java.io.IOException;
import java.nio.charset.Charset;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.List;
import java.util.TreeSet;
import org.apache.maven.project.MavenProject;
import org.codehaus.plexus.util.DirectoryScanner;
import org.codehaus.plexus.util.xml.Xpp3Dom;

final class ProductionSources {
    static Charset encoding(MavenProject project) {
        return Charset.forName(project.getProperties().getProperty("project.build.sourceEncoding", "UTF-8"));
    }

    static List<Path> roots(MavenProject project) {
        return project.getCompileSourceRoots().stream().map(s -> resolve(project, s))
                .filter(Files::isDirectory).filter(path -> !path.startsWith(resolve(project, project.getBuild().getDirectory())))
                .distinct().sorted().toList();
    }

    static List<Path> files(MavenProject project) throws IOException {
        var compiler = project.getGoalConfiguration("org.apache.maven.plugins", "maven-compiler-plugin", "default-compile", "compile");
        var excluded = new ArrayList<Path>();
        excluded.add(resolve(project, project.getBuild().getDirectory()));
        project.getTestCompileSourceRoots().forEach(s -> excluded.add(resolve(project, s)));
        var files = new TreeSet<Path>();
        for (Path root : roots(project)) {
            if (excluded.stream().anyMatch(root::startsWith)) continue;
            var scanner = new DirectoryScanner();
            scanner.setBasedir(root.toFile());
            scanner.setIncludes(patterns(compiler, "includes", List.of("**/*.java")).toArray(String[]::new));
            var excludes = new ArrayList<>(patterns(compiler, "excludes", List.of()));
            for (var dir : excluded) {
                if (dir.startsWith(root)) excludes.add(root.relativize(dir) + "/**");
            }
            scanner.setExcludes(excludes.toArray(String[]::new));
            scanner.addDefaultExcludes();
            scanner.scan();
            for (var name : scanner.getIncludedFiles()) {
                if (name.endsWith(".java")) files.add(root.resolve(name));
            }
        }
        return List.copyOf(files);
    }

    private static List<String> patterns(Xpp3Dom compiler, String key, List<String> defaults) {
        var group = compiler == null ? null : compiler.getChild(key);
        if (group == null) return defaults;
        var values = group.getChildCount() == 0 ? new Xpp3Dom[]{group} : group.getChildren();
        var patterns = Arrays.stream(values).filter(value -> value.getValue() != null)
                .flatMap(value -> Arrays.stream(value.getValue().split(",")))
                .map(String::strip).filter(value -> !value.isEmpty()).toList();
        return patterns.isEmpty() ? defaults : patterns;
    }

    private static Path resolve(MavenProject project, String path) {
        return project.getBasedir().toPath().resolve(path).toAbsolutePath().normalize();
    }
}
