package survey;

import java.nio.file.Path;
import java.util.HashMap;
import java.util.Map;
import org.kie.api.KieBase;
import org.kie.api.event.process.DefaultProcessEventListener;
import org.kie.api.event.process.ProcessNodeTriggeredEvent;
import org.kie.api.io.ResourceType;
import org.kie.api.runtime.KieSession;
import org.kie.api.runtime.process.ProcessInstance;
import org.kie.api.runtime.process.WorkItem;
import org.kie.api.runtime.process.WorkItemHandler;
import org.kie.api.runtime.process.WorkItemManager;
import org.kie.internal.io.ResourceFactory;
import org.kie.internal.utils.KieHelper;

/**
 * jBPM 7, as a KieSession in memory, one KieBase per case. Needs Java 17 or older: the
 * rule compiler jBPM 7 loads does not start on Java 21. Timers run in real time.
 */
public class Main extends Harness {
  private KieBase base;
  private KieSession session;
  private long instance;
  private final Map<String, Integer> entered = new HashMap<>();
  private final Map<String, Long> waiting = new HashMap<>();

  public static void main(String[] args) throws Exception {
    // Without this jBPM refuses every node with more than one incoming or outgoing
    // flow that is not a gateway, and with it most of the survey's models.
    System.setProperty("jbpm.enable.multi.con", "true");
    new Main().run(args);
  }

  @Override protected String version() {
    String v = KieBase.class.getPackage().getImplementationVersion();
    return v == null ? "unknown" : v;
  }

  @Override protected void deploy(String caseId, String processId, Path model) {
    base = null;
    session = null;
    KieHelper helper = new KieHelper();
    helper.addResource(ResourceFactory.newFileResource(model.toFile()), ResourceType.BPMN2);
    base = helper.build();
  }

  @Override protected void start(String processId) throws Exception {
    entered.clear();
    waiting.clear();
    session = base.newKieSession();
    session.addEventListener(new DefaultProcessEventListener() {
      @Override public void beforeNodeTriggered(ProcessNodeTriggeredEvent e) {
        entered.merge(String.valueOf(e.getNodeInstance().getNode().getMetaData().get("UniqueId")), 1, Integer::sum);
      }
    });
    session.getWorkItemManager().registerWorkItemHandler("Human Task", new WorkItemHandler() {
      @Override public void executeWorkItem(WorkItem item, WorkItemManager manager) {
        waiting.put(String.valueOf(item.getParameter("NodeName")), item.getId());
      }
      @Override public void abortWorkItem(WorkItem item, WorkItemManager manager) {
        waiting.remove(String.valueOf(item.getParameter("NodeName")));
      }
    });
    instance = session.startProcess(processId).getId();
  }

  @Override protected long entered(String elementId) {
    return entered.getOrDefault(elementId, 0);
  }

  @Override protected boolean ended() {
    ProcessInstance now = session.getProcessInstance(instance);
    return now == null || now.getState() != ProcessInstance.STATE_ACTIVE;
  }

  @Override protected long incidents() {
    return 0;
  }

  @Override protected void complete(String taskId) {
    Long item = waiting.remove(taskId);
    if (item == null) throw new IllegalStateException("task " + taskId + " is not waiting");
    session.getWorkItemManager().completeWorkItem(item, null);
  }

  // No clock to move: the dialect's timers are one second, and the harness waits three.
  @Override protected void timer() throws Exception {
    Thread.sleep(3000);
  }

  @Override protected void endCase() {
    if (session != null) session.dispose();
  }
}
