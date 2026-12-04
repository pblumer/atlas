package survey;

import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.nio.file.Paths;
import java.util.ArrayList;
import java.util.List;

/**
 * The part every JVM harness of the engine survey shares (../../README.md): reading the
 * plan scripts/engine_survey.py wrote, walking its cases and steps, and writing what was
 * observed in the survey's line format. An engine's harness says how the engine deploys,
 * starts, counts, completes a task and fires a timer; it asserts nothing.
 */
public abstract class Harness {
  /** The engine's version, as the engine reports it. */
  protected abstract String version() throws Exception;

  /** Deploy the model. Throwing means the engine refused it. */
  protected abstract void deploy(String caseId, String processId, Path model) throws Exception;

  /** Start one instance and run it until nothing more happens. Throwing means the start raised an error. */
  protected abstract void start(String processId) throws Exception;

  /** How often the task or end event was entered in the instance. */
  protected abstract long entered(String elementId) throws Exception;

  protected abstract boolean ended() throws Exception;

  /** Open incidents of the instance, in whatever form the engine has them; 0 if it has none. */
  protected abstract long incidents() throws Exception;

  /** Complete the waiting task. Throwing means it does not wait. */
  protected abstract void complete(String taskId) throws Exception;

  /** Let the instance's timer fire and run until nothing more happens. */
  protected abstract void timer() throws Exception;

  /** Release what the case holds. */
  protected void endCase() throws Exception {}

  protected void close() throws Exception {}

  private static String oneLine(Throwable t) {
    Throwable root = t;
    while (root.getCause() != null && root.getCause() != root) root = root.getCause();
    String message = t.getMessage() == null ? t.toString() : t.getMessage();
    if (root != t && root.getMessage() != null && !message.contains(root.getMessage())) message += " / " + root.getMessage();
    return message.trim().replaceAll("\\s+", " ");
  }

  public final void run(String[] args) throws Exception {
    if (args.length != 2) {
      System.err.println("usage: <plan.txt> <out.txt>");
      System.exit(2);
    }
    List<String> out = new ArrayList<>();
    out.add("@engine " + version());
    out.add("@runtime Java " + System.getProperty("java.version"));
    String caseId = null, processId = null, model = null;
    String[] watch = new String[0];
    List<String> steps = new ArrayList<>();
    for (String line : Files.readAllLines(Paths.get(args[0]), StandardCharsets.UTF_8)) {
      int at = line.indexOf(' ');
      String word = at < 0 ? line : line.substring(0, at);
      String rest = at < 0 ? "" : line.substring(at + 1);
      switch (word) {
        case "case": {
          String[] f = rest.split(" ", 3);
          caseId = f[0];
          processId = f[1];
          model = f[2];
          steps.clear();
          break;
        }
        case "watch":
          watch = rest.split(",");
          break;
        case "step":
          steps.add(rest);
          break;
        case "endcase":
          System.err.println("case " + caseId);
          runCase(out, caseId, processId, Paths.get(model), watch, steps);
          break;
        case "":
          break;
        default:
          throw new IllegalArgumentException("plan: unknown directive " + line);
      }
    }
    close();
    Files.write(Paths.get(args[1]), (String.join("\n", out) + "\n").getBytes(StandardCharsets.UTF_8));
    // Engines leave non-daemon threads behind; the output is written, so leave.
    System.exit(0);
  }

  private void runCase(List<String> out, String caseId, String processId, Path model, String[] watch, List<String> steps) {
    out.add("@case " + caseId);
    try {
      try {
        deploy(caseId, processId, model);
      } catch (Throwable t) {
        out.add("@deploy refused " + oneLine(t));
        return;
      }
      out.add("@deploy ok");
      try {
        start(processId);
      } catch (Throwable t) {
        out.add("@start raised " + oneLine(t));
        return;
      }
      out.add("@start ok");
      for (String step : steps) {
        try {
          String[] f = step.split(" ", 2);
          switch (f[0]) {
            case "observe": {
              StringBuilder b = new StringBuilder("@observe " + f[1] + " ended=" + ended() + " incidents=" + incidents());
              for (String id : watch) b.append(' ').append(id).append('=').append(entered(id));
              out.add(b.toString());
              break;
            }
            case "complete":
              complete(f[1]);
              break;
            case "timer":
              timer();
              break;
            default:
              throw new IllegalArgumentException("unknown step");
          }
        } catch (Throwable t) {
          out.add("@stepfail " + step + " :: " + oneLine(t));
        }
      }
    } finally {
      try {
        endCase();
      } catch (Throwable t) {
        System.err.println("endCase: " + t);
      }
      out.add("@endcase");
    }
  }
}
