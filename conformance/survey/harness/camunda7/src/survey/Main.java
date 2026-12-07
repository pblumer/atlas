package survey;

import java.io.InputStream;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.List;
import org.camunda.bpm.engine.ProcessEngine;
import org.camunda.bpm.engine.impl.cfg.StandaloneInMemProcessEngineConfiguration;
import org.camunda.bpm.engine.runtime.Job;
import org.camunda.bpm.engine.task.Task;

/** Camunda 7, embedded with an in-memory H2 database, full history, no job executor. */
public class Main extends Harness {
  private final ProcessEngine engine;
  private String instance;

  Main() {
    StandaloneInMemProcessEngineConfiguration cfg = new StandaloneInMemProcessEngineConfiguration();
    cfg.setJdbcUrl("jdbc:h2:mem:survey;DB_CLOSE_DELAY=-1");
    // 7.20 and later refuse a model without a history time to live; the survey's models have none.
    cfg.setEnforceHistoryTimeToLive(false);
    cfg.setHistory("full");
    engine = cfg.buildProcessEngine();
  }

  public static void main(String[] args) throws Exception {
    new Main().run(args);
  }

  @Override protected String version() {
    return ProcessEngine.class.getPackage().getImplementationVersion();
  }

  @Override protected void deploy(String caseId, String processId, Path model) throws Exception {
    try (InputStream in = Files.newInputStream(model)) {
      engine.getRepositoryService().createDeployment().addInputStream(caseId + ".bpmn", in).deploy();
    }
  }

  @Override protected void start(String processId) {
    instance = null;
    instance = engine.getRuntimeService().startProcessInstanceByKey(processId).getId();
  }

  @Override protected long entered(String elementId) {
    return engine.getHistoryService().createHistoricActivityInstanceQuery().processInstanceId(instance).activityId(elementId).count();
  }

  @Override protected boolean ended() {
    return engine.getRuntimeService().createProcessInstanceQuery().processInstanceId(instance).count() == 0;
  }

  @Override protected long incidents() {
    return engine.getRuntimeService().createIncidentQuery().processInstanceId(instance).count();
  }

  @Override protected void complete(String taskId) {
    Task task = engine.getTaskService().createTaskQuery().processInstanceId(instance).taskDefinitionKey(taskId).singleResult();
    if (task == null) throw new IllegalStateException("task " + taskId + " is not waiting");
    engine.getTaskService().complete(task.getId());
  }

  // The job executor is off, so the harness executes the instance's timer job itself.
  @Override protected void timer() {
    List<Job> jobs = engine.getManagementService().createJobQuery().processInstanceId(instance).timers().list();
    if (jobs.isEmpty()) throw new IllegalStateException("no timer is armed");
    for (Job job : jobs) engine.getManagementService().executeJob(job.getId());
  }

  @Override protected void close() {
    engine.close();
  }
}
