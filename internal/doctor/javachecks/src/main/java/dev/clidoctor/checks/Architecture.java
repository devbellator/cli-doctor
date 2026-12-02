package dev.clidoctor.checks;

import com.google.gson.JsonElement;
import com.google.gson.JsonObject;
import com.google.gson.JsonParser;
import com.sun.source.tree.ClassTree;
import com.sun.source.tree.CompilationUnitTree;
import com.sun.source.util.JavacTask;
import com.tngtech.archunit.ArchConfiguration;
import com.tngtech.archunit.core.domain.Dependency;
import com.tngtech.archunit.core.domain.JavaClass;
import com.tngtech.archunit.core.domain.JavaClasses;
import com.tngtech.archunit.core.domain.PackageMatcher;
import com.tngtech.archunit.core.importer.ClassFileImporter;
import java.io.IOException;
import java.nio.charset.Charset;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.Collections;
import java.util.HashMap;
import java.util.HashSet;
import java.util.Iterator;
import java.util.Comparator;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.TreeMap;
import java.util.TreeSet;
import java.util.stream.Collectors;
import javax.tools.DiagnosticCollector;
import javax.tools.JavaFileObject;
import javax.tools.ToolProvider;
import org.apache.maven.project.MavenProject;

final class Architecture {
    private static final Comparator<Dependency> DEPENDENCY_ORDER = Comparator
            .comparingInt((Dependency dependency) -> dependency.getSourceCodeLocation().getLineNumber() > 0 ? 0 : 1)
            .thenComparing(dependency -> dependency.getOriginClass().getName())
            .thenComparing(dependency -> dependency.getTargetClass().getName())
            .thenComparingInt(dependency -> dependency.getSourceCodeLocation().getLineNumber())
            .thenComparing(Dependency::getDescription);

    private Architecture() {}

    static int scan(List<MavenProject> projects, Path scanRoot, List<Diagnostic> findings) throws Exception {
        Map<String, Source> sources = new TreeMap<>();
        List<Path> classFiles = new ArrayList<>();
        List<String> problems = new ArrayList<>();
        int fileCount = 0;
        for (MavenProject project : projects) {
            List<Path> files = ProductionSources.files(project);
            fileCount += files.size();
            try {
                collectClasses(project, files, sources, classFiles);
            } catch (IOException | IllegalArgumentException exception) {
                problems.add(project.getId() + ": " + exception.getMessage());
            }
        }
        if (!classFiles.isEmpty()) {
            // Only explicit reactor class files enter the graph. External types remain dependency targets.
            JavaClasses imported = ArchConfiguration.withThreadLocalScope(configuration -> {
                configuration.setResolveMissingDependenciesFromClassPath(false);
                return new ClassFileImporter().importPaths(classFiles);
            });
            Map<String, Source> importedSources = new TreeMap<>();
            for (JavaClass javaClass : imported) {
                Source source = sourceFor(javaClass.getName(), sources);
                if (source != null) {
                    importedSources.put(javaClass.getName(), source);
                }
            }
            for (String expected : sources.keySet()) {
                if (!importedSources.containsKey(expected)) {
                    problems.add("Unable to import compiled production class " + expected);
                }
            }
            List<Dependency> dependencies = new ArrayList<>();
            for (JavaClass javaClass : imported) {
                if (importedSources.containsKey(javaClass.getName())) {
                    dependencies.addAll(javaClass.getDirectDependenciesFromSelf());
                }
            }
            dependencies.sort(DEPENDENCY_ORDER);
            findCycles(dependencies, importedSources, findings);
            try {
                findForbiddenDependencies(scanRoot, dependencies, importedSources, findings);
            } catch (IllegalArgumentException | IOException exception) {
                problems.add(exception.getMessage());
            }
        } else {
            try {
                boundaries(scanRoot);
            } catch (IllegalArgumentException | IOException exception) {
                problems.add(exception.getMessage());
            }
        }
        if (!problems.isEmpty()) {
            throw new IOException(String.join("; ", problems));
        }
        return fileCount;
    }

    private static void collectClasses(MavenProject project, List<Path> files, Map<String, Source> sources,
            List<Path> classFiles) throws IOException {
        if (files.isEmpty()) {
            return;
        }
        var compiler = ToolProvider.getSystemJavaCompiler();
        if (compiler == null) {
            throw new IOException("Architecture checks require a JDK with the Java compiler");
        }
        Charset encoding = ProductionSources.encoding(project);
        var diagnostics = new DiagnosticCollector<JavaFileObject>();
        try (var manager = compiler.getStandardFileManager(diagnostics, null, encoding)) {
            var task = (JavacTask) compiler.getTask(null, manager, diagnostics, List.of("-proc:none"), null,
                    manager.getJavaFileObjectsFromPaths(files));
            for (CompilationUnitTree unit : task.parse()) {
                Path sourcePath = Path.of(unit.getSourceFile().toUri()).toAbsolutePath().normalize();
                String packageName = unit.getPackageName() == null ? "" : unit.getPackageName().toString();
                Path directory = Path.of(project.getBuild().getOutputDirectory()).resolve(packageName.replace('.', '/'));
                Source source = new Source(project.getGroupId() + ":" + project.getArtifactId(), sourcePath, encoding);
                List<String> names = new ArrayList<>();
                for (var declaration : unit.getTypeDecls()) {
                    if (declaration instanceof ClassTree type && !type.getSimpleName().isEmpty()) {
                        names.add(type.getSimpleName().toString());
                    }
                }
                if (!unit.getPackageAnnotations().isEmpty()) {
                    names.add("package-info");
                }
                for (String name : names) {
                    Path compiled = directory.resolve(name + ".class");
                    if (!Files.isRegularFile(compiled)
                            || Files.getLastModifiedTime(compiled).compareTo(Files.getLastModifiedTime(sourcePath)) < 0) {
                        throw new IOException("Missing or stale compiled class for " + sourcePath
                                + ". Compile the production sources before checking architecture");
                    }
                    String qualifiedName = packageName.isEmpty() ? name : packageName + "." + name;
                    if (sources.putIfAbsent(qualifiedName, source) != null) {
                        throw new IOException("Duplicate production class " + qualifiedName + " across selected modules");
                    }
                    classFiles.add(compiled);
                    // Old inner classes may survive incremental compilation after their declarations are deleted.
                    try (var siblings = Files.list(directory)) {
                        for (Path sibling : siblings.filter(path -> path.getFileName().toString().startsWith(name + "$"))
                                .filter(path -> path.getFileName().toString().endsWith(".class")).sorted().toList()) {
                            if (Files.getLastModifiedTime(sibling).compareTo(Files.getLastModifiedTime(sourcePath)) >= 0) {
                                classFiles.add(sibling);
                            }
                        }
                    }
                }
            }
            for (var diagnostic : diagnostics.getDiagnostics()) {
                if (diagnostic.getKind() == javax.tools.Diagnostic.Kind.ERROR) {
                    throw new IOException("Could not parse production source for architecture: "
                            + diagnostic.getMessage(null));
                }
            }
        }
    }

    private static Source sourceFor(String className, Map<String, Source> sources) {
        String candidate = className;
        while (!sources.containsKey(candidate) && candidate.lastIndexOf('$') >= 0) {
            candidate = candidate.substring(0, candidate.lastIndexOf('$'));
        }
        return sources.get(candidate);
    }

    private static void findCycles(List<Dependency> dependencies, Map<String, Source> sources,
            List<Diagnostic> findings) throws IOException {
        Map<String, Map<String, Dependency>> graph = new TreeMap<>();
        for (Dependency dependency : dependencies) {
            String origin = dependency.getOriginClass().getPackageName();
            String target = dependency.getTargetClass().getPackageName();
            if (!origin.equals(target) && sources.containsKey(dependency.getTargetClass().getName())) {
                graph.computeIfAbsent(origin, ignored -> new TreeMap<>()).putIfAbsent(target, dependency);
                graph.computeIfAbsent(target, ignored -> new TreeMap<>());
            }
        }
        for (Set<String> component : components(graph)) {
            if (component.size() < 2) {
                continue;
            }
            List<Dependency> cycle = representativeCycle(component, graph);
            String path = cycle.stream().map(edge -> displayPackage(edge.getOriginClass().getPackageName()))
                    .collect(Collectors.joining(" -> ")) + " -> "
                    + displayPackage(cycle.get(0).getOriginClass().getPackageName());
            String evidence = cycle.stream().map(Dependency::getDescription).collect(Collectors.joining("\n"));
            String packages = component.stream().limit(12).map(Architecture::displayPackage).collect(Collectors.joining(", "));
            if (component.size() > 12) {
                packages += ", …";
            }
            findings.add(diagnostic("PackageCycle", "warning", cycle.get(0), sources,
                    "A group of " + component.size() + " production packages is mutually reachable: " + packages
                            + ". Representative directed cycle: " + path + ".\n" + evidence,
                    "Break the listed cycle by moving shared types into a lower-level package or introducing an interface owned by the consuming layer. This finding represents one strongly connected package group. Rerun architecture checks after changing dependencies to discover any remaining cycle in that group."));
        }
    }

    private static List<Set<String>> components(Map<String, Map<String, Dependency>> graph) {
        Set<String> visited = new HashSet<>();
        List<String> finished = new ArrayList<>();
        Map<String, Set<String>> reverse = new TreeMap<>();
        graph.forEach((origin, targets) -> {
            reverse.computeIfAbsent(origin, ignored -> new TreeSet<>());
            targets.keySet().forEach(target -> reverse.computeIfAbsent(target, ignored -> new TreeSet<>()).add(origin));
        });
        // Iterative depth-first traversal avoids exhausting the JVM stack on large package graphs.
        for (String start : graph.keySet()) {
            if (!visited.add(start)) {
                continue;
            }
            var stack = new ArrayDeque<Traversal>();
            stack.push(new Traversal(start, graph.get(start).keySet().iterator()));
            while (!stack.isEmpty()) {
                Traversal current = stack.peek();
                if (current.targets().hasNext()) {
                    String target = current.targets().next();
                    if (visited.add(target)) {
                        stack.push(new Traversal(target, graph.get(target).keySet().iterator()));
                    }
                } else {
                    finished.add(stack.pop().node());
                }
            }
        }
        visited.clear();
        Collections.reverse(finished);
        List<Set<String>> result = new ArrayList<>();
        for (String start : finished) {
            if (!visited.add(start)) {
                continue;
            }
            Set<String> component = new TreeSet<>();
            var pending = new ArrayDeque<String>();
            pending.push(start);
            while (!pending.isEmpty()) {
                String node = pending.pop();
                component.add(node);
                for (String target : reverse.get(node)) {
                    if (visited.add(target)) {
                        pending.push(target);
                    }
                }
            }
            result.add(component);
        }
        result.sort(Comparator.comparing(component -> component.iterator().next()));
        return result;
    }

    private static List<Dependency> representativeCycle(Set<String> component,
            Map<String, Map<String, Dependency>> graph) {
        String start = component.iterator().next();
        String next = graph.get(start).keySet().stream().filter(component::contains).findFirst().orElseThrow();
        Map<String, String> predecessor = new HashMap<>();
        var pending = new ArrayDeque<String>();
        predecessor.put(next, null);
        pending.add(next);
        while (!predecessor.containsKey(start)) {
            String current = pending.remove();
            for (String target : graph.get(current).keySet()) {
                if (component.contains(target) && !predecessor.containsKey(target)) {
                    predecessor.put(target, current);
                    pending.add(target);
                }
            }
        }
        List<Dependency> path = new ArrayList<>();
        for (String target = start; !target.equals(next); target = predecessor.get(target)) {
            path.add(graph.get(predecessor.get(target)).get(target));
        }
        Collections.reverse(path);
        path.add(0, graph.get(start).get(next));
        return path;
    }

    private static String displayPackage(String packageName) {
        return packageName.isEmpty() ? "<default package>" : packageName;
    }

    private static void findForbiddenDependencies(Path root, List<Dependency> dependencies, Map<String, Source> sources,
            List<Diagnostic> findings) throws IOException {
        List<Boundary> configured = boundaries(root);
        for (Dependency dependency : dependencies) {
            for (Boundary boundary : configured) {
                if (boundary.from().matches(dependency.getOriginClass().getPackageName())
                        && boundary.to().matches(dependency.getTargetClass().getPackageName())) {
                    findings.add(diagnostic("ForbiddenDependency", "error", dependency, sources,
                            "The configured boundary forbids " + boundary.fromPattern() + " -> " + boundary.toPattern()
                                    + ". " + dependency.getDescription(),
                            "Remove this dependency or move the shared contract to a package permitted by the architecture boundary in .cli-doctor.json."));
                }
            }
        }
    }

    private static List<Boundary> boundaries(Path root) throws IOException {
        Path config = root.resolve(".cli-doctor.json");
        if (!Files.exists(config)) {
            return List.of();
        }
        try {
            JsonObject object = JsonParser.parseString(Files.readString(config, StandardCharsets.UTF_8)).getAsJsonObject();
            JsonObject java = optionalObject(object, "java");
            JsonObject architecture = optionalObject(java, "architecture");
            JsonElement entries = architecture.get("forbiddenDependencies");
            if (entries == null) {
                return List.of();
            }
            if (!entries.isJsonArray()) {
                throw new IllegalArgumentException("forbiddenDependencies must be an array");
            }
            Map<String, Boundary> boundaries = new TreeMap<>();
            for (JsonElement entry : entries.getAsJsonArray()) {
                JsonObject boundary = entry.getAsJsonObject();
                String from = pattern(boundary, "from");
                String to = pattern(boundary, "to");
                boundaries.putIfAbsent(from + "\n" + to,
                        new Boundary(from, to, PackageMatcher.of(from), PackageMatcher.of(to)));
            }
            return List.copyOf(boundaries.values());
        } catch (RuntimeException exception) {
            throw new IllegalArgumentException("Invalid architecture configuration in " + config + ": " + exception.getMessage(), exception);
        }
    }

    private static JsonObject optionalObject(JsonObject parent, String key) {
        JsonElement element = parent.get(key);
        return element == null ? new JsonObject() : element.getAsJsonObject();
    }

    private static String pattern(JsonObject object, String key) {
        JsonElement element = object.get(key);
        if (element == null || !element.isJsonPrimitive() || !element.getAsJsonPrimitive().isString()
                || element.getAsString().isBlank()) {
            throw new IllegalArgumentException("Each forbidden dependency needs nonempty string from and to patterns");
        }
        return element.getAsString();
    }

    private static Diagnostic diagnostic(String rule, String severity, Dependency dependency, Map<String, Source> sources,
            String message, String suggestedFix) throws IOException {
        Source source = sources.get(dependency.getOriginClass().getName());
        int line = dependency.getSourceCodeLocation().getLineNumber();
        String excerpt = null;
        if (line > 0) {
            List<String> lines = source.lines();
            if (line <= lines.size()) {
                excerpt = lines.get(line - 1).strip();
            } else {
                line = 0;
            }
        }
        return new Diagnostic("architecture", rule, severity, source.module(), source.path().toString(), line, 0,
                excerpt, message, suggestedFix);
    }

    private static final class Source {
        private final String module;
        private final Path path;
        private final Charset encoding;
        private List<String> lines;

        private Source(String module, Path path, Charset encoding) {
            this.module = module;
            this.path = path;
            this.encoding = encoding;
        }

        private List<String> lines() throws IOException {
            if (lines == null) {
                lines = Files.readAllLines(path, encoding);
            }
            return lines;
        }

        private String module() {
            return module;
        }

        private Path path() {
            return path;
        }
    }

    private record Traversal(String node, Iterator<String> targets) {}

    private record Boundary(String fromPattern, String toPattern, PackageMatcher from, PackageMatcher to) {}

}
