package survey;

import java.io.InputStream;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.List;
import org.flowable.engine.ProcessEngine;
import org.flowable.engine.impl.cfg.StandaloneInMemProcessEngineConfiguration;
import org.flowable.job.api.Job;
import org.flowable.task.api.Task;

/** Flowable, embedded with an in-memory H2 database, full history, no async executor. */
public class Main extends Harness {
  private final ProcessEngine engine;
  private String instance;

  Main() {
    StandaloneInMemProcessEngineConfiguration cfg = new StandaloneInMemProcessEngineConfiguration();
    cfg.setJdbcUrl("jdbc:h2:mem:survey;DB_CLOSE_DELAY=-1");
    cfg.setHistory("full");
    cfg.setAsyncExecutorActivate(false);
    engine = cfg.buildProcessEngine();
  }

  public static void main(String[] args) throws Exception {
    new Main().run(args);
  }

  @Override protected String version() {
    return ProcessEngine.VERSION;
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

  // Flowable has no incidents; a job that ran out of retries is the nearest thing.
  @Override protected long incidents() {
    return engine.getManagementService().createDeadLetterJobQuery().processInstanceId(instance).count();
  }

  @Override protected void complete(String taskId) {
    Task task = engine.getTaskService().createTaskQuery().processInstanceId(instance).taskDefinitionKey(taskId).singleResult();
    if (task == null) throw new IllegalStateException("task " + taskId + " is not waiting");
    engine.getTaskService().complete(task.getId());
  }

  // The async executor is off, so the harness makes the instance's timer job due and executes it.
  @Override protected void timer() {
    List<Job> jobs = engine.getManagementService().createTimerJobQuery().processInstanceId(instance).list();
    if (jobs.isEmpty()) throw new IllegalStateException("no timer is armed");
    for (Job job : jobs) {
      engine.getManagementService().moveTimerToExecutableJob(job.getId());
      engine.getManagementService().executeJob(job.getId());
    }
  }

  @Override protected void close() {
    engine.close();
  }
}
