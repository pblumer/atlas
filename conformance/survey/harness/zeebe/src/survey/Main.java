package survey;

import io.camunda.zeebe.client.ZeebeClient;
import io.camunda.zeebe.client.api.response.ActivatedJob;
import io.camunda.zeebe.process.test.api.ZeebeTestEngine;
import io.camunda.zeebe.process.test.engine.EngineFactory;
import io.camunda.zeebe.protocol.record.Record;
import io.camunda.zeebe.protocol.record.ValueType;
import io.camunda.zeebe.protocol.record.intent.IncidentIntent;
import io.camunda.zeebe.protocol.record.intent.ProcessInstanceIntent;
import io.camunda.zeebe.protocol.record.value.BpmnElementType;
import io.camunda.zeebe.protocol.record.value.IncidentRecordValue;
import io.camunda.zeebe.protocol.record.value.ProcessInstanceRecordValue;
import java.nio.file.Files;
import java.nio.file.Path;
import java.time.Duration;
import java.util.List;

/**
 * Zeebe, as the in-memory engine of zeebe-process-test (the stream processor without a
 * broker or cluster). What happened is read from the engine's record stream.
 */
public class Main extends Harness {
  private static final Duration IDLE = Duration.ofSeconds(20);
  private final ZeebeTestEngine engine;
  private final ZeebeClient client;
  private long instance;

  Main() {
    engine = EngineFactory.create();
    engine.start();
    client = engine.createClient();
  }

  public static void main(String[] args) throws Exception {
    new Main().run(args);
  }

  @Override protected String version() {
    return client.newTopologyRequest().send().join().getGatewayVersion();
  }

  @Override protected void deploy(String caseId, String processId, Path model) throws Exception {
    client.newDeployResourceCommand().addResourceBytes(Files.readAllBytes(model), caseId + ".bpmn").send().join();
  }

  @Override protected void start(String processId) throws Exception {
    instance = -1;
    instance = client.newCreateInstanceCommand().bpmnProcessId(processId).latestVersion().send().join().getProcessInstanceKey();
    idle();
  }

  private void idle() throws Exception {
    engine.waitForIdleState(IDLE);
    // A second look: a command the first wait let through can leave more to do.
    Thread.sleep(200);
    engine.waitForIdleState(IDLE);
  }

  private long count(ProcessInstanceIntent intent, String elementId, BpmnElementType type) {
    long n = 0;
    for (Record<?> r : engine.getRecordStreamSource().getRecords()) {
      if (r.getValueType() != ValueType.PROCESS_INSTANCE || r.getIntent() != intent) continue;
      ProcessInstanceRecordValue v = (ProcessInstanceRecordValue) r.getValue();
      if (v.getProcessInstanceKey() != instance) continue;
      if (elementId != null && !elementId.equals(v.getElementId())) continue;
      if (type != null && v.getBpmnElementType() != type) continue;
      n++;
    }
    return n;
  }

  @Override protected long entered(String elementId) {
    return count(ProcessInstanceIntent.ELEMENT_ACTIVATED, elementId, null);
  }

  @Override protected boolean ended() {
    return count(ProcessInstanceIntent.ELEMENT_COMPLETED, null, BpmnElementType.PROCESS)
        + count(ProcessInstanceIntent.ELEMENT_TERMINATED, null, BpmnElementType.PROCESS) > 0;
  }

  @Override protected long incidents() {
    long n = 0;
    for (Record<?> r : engine.getRecordStreamSource().getRecords()) {
      if (r.getValueType() != ValueType.INCIDENT) continue;
      if (((IncidentRecordValue) r.getValue()).getProcessInstanceKey() != instance) continue;
      if (r.getIntent() == IncidentIntent.CREATED) n++;
      if (r.getIntent() == IncidentIntent.RESOLVED) n--;
    }
    return n;
  }

  @Override protected void complete(String taskId) throws Exception {
    List<ActivatedJob> jobs = client.newActivateJobsCommand().jobType(taskId).maxJobsToActivate(10).send().join().getJobs();
    boolean found = false;
    for (ActivatedJob job : jobs) {
      if (job.getProcessInstanceKey() != instance) continue;
      client.newCompleteCommand(job.getKey()).send().join();
      found = true;
    }
    if (!found) throw new IllegalStateException("task " + taskId + " is not waiting");
    idle();
  }

  @Override protected void timer() throws Exception {
    engine.increaseTime(Duration.ofMinutes(1));
    idle();
  }

  // An instance that did not end would leave its job to the next case of the same task type.
  @Override protected void endCase() throws Exception {
    if (instance >= 0 && !ended()) {
      try {
        client.newCancelInstanceCommand(instance).send().join();
        idle();
      } catch (Exception e) {
        System.err.println("cancel: " + e.getMessage());
      }
    }
  }

  @Override protected void close() throws Exception {
    client.close();
    engine.stop();
  }
}
