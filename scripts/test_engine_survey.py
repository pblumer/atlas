"""Engine survey guards: the neutral subset, the dialects, the verdicts and the report."""
from __future__ import annotations

from copy import deepcopy
from pathlib import Path
import sys
import unittest
import xml.etree.ElementTree as ET

sys.path.insert(0, str(Path(__file__).resolve().parent))
import engine_survey as survey  # noqa: E402

NS = {"b": survey.BPMN, "z": survey.ZEEBE}


def neutral(body: str) -> survey.Neutral:
    return survey.Neutral("t", f'<definitions xmlns="{survey.BPMN}" id="d"><process id="p" isExecutable="true">{body}</process></definitions>')


SMALL = ('<startEvent id="s"/><inclusiveGateway id="g" default="f3"/><task id="a"/><userTask id="x"/>'
         '<boundaryEvent id="bx" attachedToRef="x" cancelActivity="true"><timerEventDefinition><timeDuration>PT30S</timeDuration>'
         '</timerEventDefinition></boundaryEvent><endEvent id="e"/>'
         '<sequenceFlow id="f1" sourceRef="s" targetRef="g"/>'
         '<sequenceFlow id="f2" sourceRef="g" targetRef="a"><conditionExpression>true</conditionExpression></sequenceFlow>'
         '<sequenceFlow id="f3" sourceRef="g" targetRef="x"/>'
         '<sequenceFlow id="f4" sourceRef="a" targetRef="e"/><sequenceFlow id="f5" sourceRef="x" targetRef="e"/>'
         '<sequenceFlow id="f6" sourceRef="bx" targetRef="e"/>')


class NeutralSubsetTests(unittest.TestCase):
    def test_reads_nodes_flows_and_conditions(self):
        n = neutral(SMALL)
        self.assertEqual([x["id"] for x in n.nodes], ["s", "g", "a", "x", "bx", "e"])
        self.assertEqual({f["id"]: f["condition"] for f in n.flows},
                         {"f1": None, "f2": "true", "f3": None, "f4": None, "f5": None, "f6": None})
        self.assertEqual(n.degree("e"), (3, 0))

    def test_refuses_what_no_dialect_was_written_for(self):
        bad = [
            '<startEvent id="s"/><serviceTask id="a"/>',
            '<startEvent id="s" name="x"/>',
            '<startEvent id="s"/><task id="a"/><sequenceFlow id="f" sourceRef="s" targetRef="a"><conditionExpression>x &gt; 1</conditionExpression></sequenceFlow>',
            '<startEvent id="s"/><sequenceFlow id="f" sourceRef="s" targetRef="nowhere"/>',
            '<startEvent id="s"/><startEvent id="s"/>',
            '<task id="a"/><boundaryEvent id="b" attachedToRef="a" cancelActivity="true"><timerEventDefinition><timeDuration>PT30S</timeDuration></timerEventDefinition></boundaryEvent>',
            '<userTask id="a"/><boundaryEvent id="b" attachedToRef="a"><timerEventDefinition><timeDuration>PT30S</timeDuration></timerEventDefinition></boundaryEvent>',
            '<exclusiveGateway id="g" default="none"/>',
            # Clauses 10.5.2 and 10.5.3: start and end events come together or not at all.
            '<startEvent id="s"/><task id="a"/><sequenceFlow id="f" sourceRef="s" targetRef="a"/>',
            '<task id="a"/><endEvent id="e"/><sequenceFlow id="f" sourceRef="a" targetRef="e"/>',
        ]
        for body in bad:
            with self.assertRaises(survey.SurveyError, msg=body):
                neutral(body)


class DialectTests(unittest.TestCase):
    def test_every_dialect_keeps_ids_flows_and_conditions_one_for_one(self):
        n = neutral(SMALL)
        for engine in survey.ENGINES:
            root = ET.fromstring(survey.dialect(engine, n))
            proc = root.find("b:process", NS)
            self.assertEqual(proc.get("id"), "p", engine)
            flows = proc.findall("b:sequenceFlow", NS)
            self.assertEqual([(f.get("id"), f.get("sourceRef"), f.get("targetRef")) for f in flows],
                             [(f["id"], f["source"], f["target"]) for f in n.flows], engine)
            self.assertEqual([f.get("id") for f in flows if f.find("b:conditionExpression", NS) is not None], ["f2"], engine)
            nodes = [c.get("id") for c in proc if not c.tag.endswith("sequenceFlow")]
            self.assertEqual(nodes, [x["id"] for x in n.nodes], engine)
            self.assertEqual(proc.find("b:inclusiveGateway", NS).get("default"), "f3", engine)

    def test_a_waiting_task_and_a_condition_in_each_dialect(self):
        n = neutral(SMALL)
        expected = {
            "atlas": ("serviceTask", "= true"), "zeebe": ("serviceTask", "=true"),
            "bpmn-engine": ("userTask", "next(null, true);"), "camunda7": ("userTask", "${true}"),
            "flowable": ("userTask", "${true}"), "jbpm": ("userTask", "return true;"),
        }
        self.assertEqual(set(expected), set(survey.ENGINES))
        for engine, (wait, condition) in expected.items():
            proc = ET.fromstring(survey.dialect(engine, n)).find("b:process", NS)
            x = [c for c in proc if c.get("id") == "x"][0]
            self.assertTrue(x.tag.endswith(wait), engine)
            self.assertEqual(proc.find("b:sequenceFlow[@id='f2']/b:conditionExpression", NS).text, condition, engine)
        zeebe = ET.fromstring(survey.dialect("zeebe", n)).find("b:process", NS)
        self.assertEqual(zeebe.find("b:serviceTask/b:extensionElements/z:taskDefinition", NS).get("type"), "x")

    def test_timers_are_shortened_only_where_the_clock_cannot_be_moved(self):
        n = neutral(SMALL)
        for engine in survey.ENGINES:
            text = ET.fromstring(survey.dialect(engine, n)).find(".//b:timeDuration", NS).text
            self.assertEqual(text, survey.REAL_TIME_TIMER.get(engine, "PT30S"), engine)

    def test_jbpm_gateways_carry_a_direction(self):
        n = neutral(SMALL + '<parallelGateway id="j"/><sequenceFlow id="f7" sourceRef="a" targetRef="j"/>'
                    '<sequenceFlow id="f8" sourceRef="x" targetRef="j"/>')
        proc = ET.fromstring(survey.dialect("jbpm", n)).find("b:process", NS)
        self.assertEqual(proc.find("b:inclusiveGateway", NS).get("gatewayDirection"), "Diverging")
        self.assertEqual(proc.find("b:parallelGateway", NS).get("gatewayDirection"), "Converging")


class CatalogueTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.doc = survey.load_cases()
        cls.rows = survey.registry_rows()

    def test_the_catalogue_is_sound(self):
        self.assertEqual(survey.validate(self.doc, self.rows), [])

    def broken(self, change):
        doc = deepcopy(self.doc)
        change(next(c for c in doc["cases"] if c["id"] == "incl-join-boundary-taken"))
        return " ".join(survey.validate(doc, self.rows))

    def test_validation_catches_a_case_that_cannot_be_judged(self):
        self.assertIn("not in the conformance register", self.broken(lambda c: c.update(rows=["FLOW-99"])))
        self.assertIn("is not a task or end event", self.broken(lambda c: c.update(watch=["join"])))
        self.assertIn("is not understood", self.broken(lambda c: c.update(steps=["observe end", "poke x"])))
        self.assertIn("does not name a userTask", self.broken(lambda c: c.update(steps=["complete after", "observe end"])))
        self.assertIn("has no observe step", self.broken(lambda c: c.update(steps=["observe end"])))
        self.assertIn("a reading is named if and only if", self.broken(lambda c: c.pop("reading")))
        self.assertIn("if and only if the text decides", self.broken(lambda c: c.update(basis="none", reading=None)))
        self.assertIn("is not watched", self.broken(lambda c: c["expected"]["observations"]["end"]["counts"].update(a=1)))
        self.assertIn("does not exist", self.broken(lambda c: c.update(model="no-such-model")))

    def test_every_expectation_cites_a_clause_and_derives_itself(self):
        for case in self.doc["cases"]:
            self.assertRegex(case["clause"], r"^OMG BPMN 2\.0\.2 ", case["id"])
            self.assertTrue(case["quote"] and case["derivation"], case["id"])


class OutputAndVerdictTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.doc = survey.load_cases()
        cls.join = [c for c in cls.doc["cases"] if c["id"] == "incl-join-boundary-taken"][0]
        cls.noroute = [c for c in cls.doc["cases"] if c["id"] == "incl-split-no-route"][0]

    def result(self, case, engine, lines):
        parsed = survey.parse_output("\n".join([f"@case {case['id']}"] + lines + ["@endcase"]))
        got = parsed["cases"][case["id"]]
        got.pop("complete")
        got["digest"] = survey.case_digest(case, engine)
        return {"cases": {case["id"]: got}}

    def test_parse_output_reads_the_line_format(self):
        parsed = survey.parse_output("noise\n@engine 1.2\n@runtime Java 21\n@case c\n@deploy ok\n@start ok\n"
                                     "@observe end ended=true incidents=2 a=1 b=0\n@stepfail complete x :: task x is not waiting\n@endcase\n")
        self.assertEqual(parsed["version"], "1.2")
        self.assertEqual(parsed["cases"]["c"]["observations"]["end"], {"counts": {"a": 1, "b": 0}, "ended": True, "incidents": 2})
        self.assertEqual(parsed["cases"]["c"]["stepFailures"], [{"step": "complete x", "message": "task x is not waiting"}])
        with self.assertRaises(survey.SurveyError):
            survey.parse_output("@observe end ended=true\n")

    def test_conforms_and_deviates(self):
        good = self.result(self.join, "flowable", ["@deploy ok", "@start ok", "@observe waiting ended=false incidents=0 after=1",
                                                   "@observe end ended=true incidents=0 after=2"])
        self.assertEqual(survey.verdict(self.join, "flowable", good), ("conforms", []))
        late = self.result(self.join, "flowable", ["@deploy ok", "@start ok", "@observe waiting ended=false incidents=0 after=0",
                                                   "@observe end ended=false incidents=0 after=1"])
        v, diffs = survey.verdict(self.join, "flowable", late)
        self.assertEqual(v, "deviates")
        self.assertEqual(len(diffs), 3)

    def test_a_failed_step_and_a_missing_observation_deviate(self):
        got = self.result(self.join, "flowable", ["@deploy ok", "@start ok", "@observe waiting ended=false incidents=0 after=1",
                                                  "@stepfail timer :: no timer is armed"])
        v, diffs = survey.verdict(self.join, "flowable", got)
        self.assertEqual(v, "deviates")
        self.assertTrue(any("no timer is armed" in d for d in diffs) and any("end: not observed" in d for d in diffs))

    def test_refused_and_no_result_are_not_deviations(self):
        refused = self.result(self.join, "jbpm", ["@deploy refused nope"])
        self.assertEqual(survey.verdict(self.join, "jbpm", refused), ("refused", ["nope"]))
        broken = {"cases": {self.join["id"]: {"harnessError": "x", "digest": survey.case_digest(self.join, "jbpm")}}}
        self.assertEqual(survey.verdict(self.join, "jbpm", broken)[0], "no result")

    def test_a_result_of_a_changed_case_is_not_shown(self):
        got = self.result(self.join, "zeebe", ["@deploy ok", "@start ok"])
        changed = deepcopy(self.join)
        changed["steps"] = ["observe waiting", "complete x", "observe end"]
        self.assertEqual(survey.verdict(changed, "zeebe", got)[0], "not measured")
        self.assertEqual(survey.verdict(self.join, "zeebe", None)[0], "not measured")
        # The digest is per engine: another engine's result is not this engine's.
        self.assertEqual(survey.verdict(self.join, "bpmn-engine", got)[0], "not measured")

    def test_an_expected_error_at_the_start(self):
        raised = self.result(self.noroute, "camunda7", ["@deploy ok", "@start raised no flow"])
        self.assertEqual(survey.verdict(self.noroute, "camunda7", raised), ("conforms", []))
        incident = self.result(self.noroute, "camunda7", ["@deploy ok", "@start ok", "@observe end ended=false incidents=1 a=0 b=0 d=0"])
        self.assertEqual(survey.verdict(self.noroute, "camunda7", incident)[0], "deviates")

    def test_a_case_the_text_does_not_decide_is_only_observed(self):
        open_case = deepcopy(self.join)
        open_case.update(basis="none", reading=None, expected=None)
        got = self.result(open_case, "zeebe", ["@deploy ok", "@start ok", "@observe waiting ended=false incidents=0 after=0",
                                               "@observe end ended=true incidents=0 after=1"])
        self.assertEqual(survey.verdict(open_case, "zeebe", got), ("observed", []))
        self.assertEqual(survey.expected_text(open_case), "the text does not decide")


class ReportTests(unittest.TestCase):
    def test_report_has_not_drifted(self):
        doc, rows = survey.load_cases(), survey.registry_rows()
        self.assertEqual(survey.REPORT.read_text(encoding="utf-8"),
                         survey.render(doc, rows, survey.load_results(), survey.load_reach(), survey.survey_clauses.load_clauses()))

    def test_report_without_results_says_not_measured(self):
        doc, rows = survey.load_cases(), survey.registry_rows()
        text = survey.render(doc, rows, {}, survey.load_reach(), survey.survey_clauses.load_clauses())
        self.assertIn("| atlas (this repository) | not measured | | |", text)
        self.assertNotIn("conforms |", text.split("## Cases")[1].split("## Case details")[0])

    def test_stored_results_name_version_and_date(self):
        for engine, result in survey.load_results().items():
            self.assertEqual(result["engine"], engine)
            self.assertTrue(result["version"], engine)
            self.assertRegex(result["measuredOn"], r"^\d{4}-\d{2}-\d{2}$", engine)


class ReachTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.doc = survey.load_cases()
        cls.rows = survey.registry_rows()
        cls.reach = survey.load_reach()

    def test_every_register_row_is_classified_once(self):
        self.assertEqual(survey.validate_reach(self.reach, self.doc, self.rows), [])
        self.assertEqual(set(self.reach["rows"]), {r["id"] for r in self.rows})

    def broken(self, change):
        reach = deepcopy(self.reach)
        change(reach)
        return " ".join(survey.validate_reach(reach, self.doc, self.rows))

    def test_validation_catches_a_classification_that_does_not_hold(self):
        self.assertIn("EVT-02 is not classified", self.broken(lambda r: r["rows"].pop("EVT-02")))
        self.assertIn("FLOW-99 is not a register row", self.broken(lambda r: r["rows"].update({"FLOW-99": {"reach": "today"}})))
        self.assertIn("unknown capability telepathy", self.broken(lambda r: r["rows"]["EVT-02"].update(needs=["telepathy"])))
        self.assertIn("names what it needs", self.broken(lambda r: r["rows"]["EVT-02"].update(needs=[])))
        self.assertIn("names one of the reasons", self.broken(lambda r: r["rows"]["MODEL-08"].update(reason="because")))
        self.assertIn("unexpected keys", self.broken(lambda r: r["rows"]["FLOW-01"].update(needs=["variables"])))
        self.assertIn("is needed by no row", self.broken(lambda r: r["capabilities"].update(
            {"spare": {"touches": "script", "title": "t", "work": "w"}})))
        self.assertIn("needs touches", self.broken(lambda r: r["capabilities"]["variables"].update(touches="magic")))

    def test_a_row_with_a_case_cannot_be_out_of_reach(self):
        problems = self.broken(lambda r: r["rows"].update({"FLOW-05": {"reach": "extension", "needs": ["variables"]}}))
        self.assertIn("FLOW-05 has the case", problems)
        self.assertIn("must be classified 'today'", problems)

    def test_the_order_opens_every_extension_row_once(self):
        extension = sorted(row for row, e in self.reach["rows"].items() if e["reach"] == "extension")
        steps = survey.opening_order(self.reach)
        self.assertEqual(sorted(row for step in steps for row in step["opens"]), extension)
        self.assertEqual(steps[-1]["total"], len(extension))
        added = [c for step in steps for c in step["add"]]
        self.assertEqual(len(added), len(set(added)))
        self.assertEqual(survey.opening_order(self.reach), steps)

    def test_a_row_opens_only_when_all_it_needs_is_there(self):
        reach = {"capabilities": {k: {"touches": "dialect"} for k in "abc"},
                 "rows": {"R1": {"reach": "extension", "needs": ["a", "b"]}, "R2": {"reach": "extension", "needs": ["c"]},
                          "R3": {"reach": "extension", "needs": ["c"]}, "R4": {"reach": "today"}}}
        self.assertEqual(survey.opening_order(reach), [{"add": ["c"], "opens": ["R2", "R3"], "total": 2},
                                                       {"add": ["a", "b"], "opens": ["R1"], "total": 3}])
        reach["capabilities"]["a"]["touches"] = "harness"
        self.assertEqual(survey.rows_open(reach, ["dialect"]), ["R2", "R3"])
        self.assertEqual(survey.rows_open(reach, ["dialect", "harness"]), ["R1", "R2", "R3"])

    def test_the_report_counts_the_three_reaches(self):
        counts = {k: sum(1 for e in self.reach["rows"].values() if e["reach"] == k) for k in survey.REACHES}
        self.assertEqual(sum(counts.values()), len(self.rows))
        text = survey.REPORT.read_text(encoding="utf-8")
        for kind in survey.REACHES:
            self.assertIn(f"| {kind} | {counts[kind]} |", text)


if __name__ == "__main__":
    unittest.main()
