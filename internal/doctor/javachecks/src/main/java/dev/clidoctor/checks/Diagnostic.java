package dev.clidoctor.checks;

record Diagnostic(String check, String rule, String severity, String module, String file, int line, int column,
                  String source, String message, String suggestedFix) {}
