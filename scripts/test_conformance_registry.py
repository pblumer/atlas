"""Regression guards: a candidate must never disappear or turn into an unearned pass."""
from __future__ import annotations

from copy import deepcopy
import json
from pathlib import Path
import sys
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parent))
import conformance_registry as registry


class ConformanceRegistryTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.data = json.loads(registry.REGISTRY.read_text(encoding="utf-8"))

    def assert_invalid(self, mutated, reason):
        with self.assertRaisesRegex(registry.RegistryError, reason):
            registry.validate(mutated)

    def test_frozen_inventory_is_valid(self):
        registry.validate(deepcopy(self.data))

    def test_report_has_not_drifted(self):
        self.assertEqual(registry.REPORT.read_text(encoding="utf-8"),
                         registry.render(self.data))

    def test_missing_registered_candidate_fails(self):
        altered = deepcopy(self.data)
        altered["requirements"] = [x for x in altered["requirements"] if x["id"] != "FLOW-10"]
        self.assert_invalid(altered, "CON0 IDs changed")

    def test_duplicate_id_fails(self):
        altered = deepcopy(self.data)
        altered["requirements"][1]["id"] = altered["requirements"][0]["id"]
        self.assert_invalid(altered, "duplicate requirement")

    def test_a_conditional_start_cannot_become_implemented(self):
        altered = deepcopy(self.data)
        next(x for x in altered["requirements"] if x["id"] == "EVT-05")["implementation"] = "implemented"
        self.assert_invalid(altered, "process-level conditional start")

    def test_a_sequential_ad_hoc_cannot_become_implemented(self):
        altered = deepcopy(self.data)
        next(x for x in altered["requirements"] if x["id"] == "ACT-12")["implementation"] = "implemented"
        self.assert_invalid(altered, "sequential ad-hoc subprocess")

    def test_a_form_that_runs_in_part_cannot_become_implemented(self):
        altered = deepcopy(self.data)
        next(x for x in altered["requirements"] if x["id"] == "FLOW-08")["implementation"] = "implemented"
        self.assert_invalid(altered, "parallel event-based gateway")

    def test_refuse_unapproved_compliance_claim(self):
        altered = deepcopy(self.data)
        altered.pop("signOff", None)
        altered["denominatorApproved"] = True
        altered["reviewState"] = "owner-accepted"
        self.assert_invalid(altered, "owner sign-off")

    def signed_off(self):
        altered = deepcopy(self.data)
        altered["denominatorApproved"] = True
        altered["reviewState"] = "owner-accepted"
        altered["signOff"] = {"by": altered["reviewers"][0], "on": "2026-12-07",
                              "covers": ["CON0 denominator (#1615)"], "basis": "accepted as it stands"}
        return altered

    def test_a_signed_off_denominator_is_valid_and_rendered(self):
        altered = self.signed_off()
        registry.validate(altered)
        text = registry.render(altered)
        self.assertIn("## Owner sign-off", text)
        self.assertNotIn("NOT approved", text)
        self.assertTrue(all(r["reviewState"] in {"provisional", "reviewed"} for r in altered["requirements"]))

    def test_sign_off_by_an_unlisted_person_fails(self):
        altered = self.signed_off()
        altered["signOff"]["by"] = "somebody-else"
        self.assert_invalid(altered, "not a listed reviewer")

    def test_sign_off_without_basis_fails(self):
        altered = self.signed_off()
        altered["signOff"]["basis"] = " "
        self.assert_invalid(altered, "on what basis")

    def test_sign_off_without_covered_gates_fails(self):
        altered = self.signed_off()
        altered["signOff"]["covers"] = []
        self.assert_invalid(altered, "which gates")

    def test_sign_off_on_an_unapproved_denominator_fails(self):
        altered = self.signed_off()
        altered["denominatorApproved"] = False
        altered["reviewState"] = "provisional"
        self.assert_invalid(altered, "owner sign-off")

    def test_reference_to_missing_code_is_rejected(self):
        altered = deepcopy(self.data)
        altered["requirements"][0]["sourceRefs"] = ["engine/not-a-file.go"]
        self.assert_invalid(altered, "missing/outside repo")

    def test_reference_to_missing_test_is_rejected(self):
        altered = deepcopy(self.data)
        item = next(x for x in altered["requirements"] if x["id"] == "FLOW-10")
        item["testRefs"] = ["compiler/parse_test.go:TestNotReallyInSource"]
        self.assert_invalid(altered, "missing test")

    def test_sample_cannot_count_without_scenario(self):
        altered = deepcopy(self.data)
        item = next(x for x in altered["requirements"] if x["id"] == "ACT-02")
        item["scenarioIds"] = []
        self.assert_invalid(altered, "sample evidence missing")

    def test_illegal_event_combination_is_not_missing_support(self):
        altered = deepcopy(self.data)
        item = next(x for x in altered["eventPositions"] if x["family"] == "Error"
                    and x["position"] == "top-start")
        item["implementation"] = "unsupported"
        self.assert_invalid(altered, "illegal construct counted as gap")

    def test_valid_event_cannot_disappear(self):
        altered = deepcopy(self.data)
        altered["eventPositions"].pop()
        self.assert_invalid(altered, "13x8 cells")

    def test_event_legality_is_locked_to_omg(self):
        altered = deepcopy(self.data)
        item = next(x for x in altered["eventPositions"] if x["family"] == "Link"
                    and x["position"] == "intermediate-throw")
        item["legal"] = False
        self.assert_invalid(altered, "contradicts OMG table")

    def test_wcp_inventory_cannot_shrink(self):
        altered = deepcopy(self.data)
        altered["wcp"] = altered["wcp"][1:]
        self.assert_invalid(altered, "43 patterns")

    def test_wcp_registration_is_not_semantics_proof(self):
        altered = deepcopy(self.data)
        next(x for x in altered["wcp"] if x["id"] == "WCP-1")["verification"] = "sample-tested"
        self.assert_invalid(altered, "registration is not proof")

    def test_separate_modeling_class_must_remain_excluded(self):
        altered = deepcopy(self.data)
        next(x for x in altered["requirements"] if x["id"] == "MODEL-07")["applicability"] = "required"
        self.assert_invalid(altered, "separate conformance class counted in execution")

    # Row review: a reviewed row is one a listed reviewer accepted exactly as it stands.

    def reviewed(self, ident="FLOW-05"):
        altered = deepcopy(self.data)
        registry.apply_review(altered, [ident], altered["reviewers"][0],
                              "formal/2013-12-09, Table 13.3 (p. 436)", "2026-12-04")
        return altered, next(x for x in altered["requirements"] if x["id"] == ident)

    def test_a_reviewed_row_is_valid_and_rendered(self):
        altered, item = self.reviewed()
        registry.validate(altered)
        self.assertEqual(item["reviewState"], "reviewed")
        self.assertIn("| FLOW-05 | " + altered["reviewers"][0] + " | 2026-12-04 |", registry.render(altered))

    def test_review_does_not_approve_the_denominator(self):
        before = deepcopy(self.data)
        altered, _ = self.reviewed()
        self.assertEqual(altered["denominatorApproved"], before["denominatorApproved"])
        self.assertEqual(altered["reviewState"], before["reviewState"])

    def test_reviewed_without_record_fails(self):
        altered = deepcopy(self.data)
        next(x for x in altered["requirements"] if x["id"] == "FLOW-05")["reviewState"] = "reviewed"
        self.assert_invalid(altered, "reviewed without a review record")

    def test_record_on_provisional_row_fails(self):
        altered, item = self.reviewed()
        item["reviewState"] = "provisional"
        self.assert_invalid(altered, "review recorded on a provisional row")

    def test_unlisted_reviewer_fails(self):
        altered, item = self.reviewed()
        item["review"]["by"] = "somebody-else"
        self.assert_invalid(altered, "not a listed reviewer")

    def test_review_needs_a_source_and_a_date(self):
        altered, item = self.reviewed()
        item["review"]["against"] = " "
        self.assert_invalid(altered, "read against")
        altered, item = self.reviewed()
        item["review"]["on"] = "4 December"
        self.assert_invalid(altered, "YYYY-MM-DD")

    def test_row_changed_after_review_fails(self):
        for field, value in (("limitations", "something else"), ("implementation", "implemented"),
                             ("testRefs", [])):
            altered, item = self.reviewed()
            item[field] = value
            self.assert_invalid(altered, "changed since its review")

    def test_deviation_changed_after_review_fails(self):
        altered, _ = self.reviewed("FLOW-13")
        next(d for d in altered["deviations"] if d["requirement"] == "FLOW-13")["statement"] = "reworded"
        self.assert_invalid(altered, "FLOW-13: changed since its review")

    def test_review_of_another_row_is_untouched_by_a_change(self):
        altered, _ = self.reviewed("FLOW-05")
        next(x for x in altered["requirements"] if x["id"] == "FLOW-06")["limitations"] = "reworded"
        registry.validate(altered)

    def test_withdrawing_a_review_restores_the_row(self):
        altered, _ = self.reviewed()
        registry.withdraw_review(altered, ["FLOW-05"])
        self.assertEqual(altered, self.data)

    def test_unknown_row_cannot_be_reviewed(self):
        with self.assertRaisesRegex(registry.RegistryError, "no such requirement"):
            registry.apply_review(deepcopy(self.data), ["FLOW-99"], "pblumer", "x", "2026-12-04")

    def test_reviewers_must_be_listed(self):
        altered = deepcopy(self.data)
        del altered["reviewers"]
        self.assert_invalid(altered, "reviewers must be a list")

    def test_event_and_pattern_rows_stay_provisional(self):
        altered = deepcopy(self.data)
        altered["eventPositions"][0]["reviewState"] = "reviewed"
        self.assert_invalid(altered, "approved without review")
        altered = deepcopy(self.data)
        altered["wcp"][0]["reviewState"] = "reviewed"
        self.assert_invalid(altered, "registration is not proof")


    def restart(self):
        return deepcopy(json.loads(registry.RESTART.read_text(encoding="utf-8")))

    def assert_restart_invalid(self, restart, reason, data=None):
        with self.assertRaisesRegex(registry.RegistryError, reason):
            registry.validate_restart(data or deepcopy(self.data), restart)

    def test_restart_inventory_is_valid(self):
        registry.validate_restart(deepcopy(self.data), self.restart())

    def test_restart_inventory_files_every_row_in_scope(self):
        altered = self.restart()
        altered["noWait"] = [n for n in altered["noWait"] if n["row"] != "FLOW-01"]
        self.assert_restart_invalid(altered, r"rows not filed: \['FLOW-01'\]")

    def test_restart_inventory_files_a_row_once(self):
        altered = self.restart()
        altered["noWait"].append({"row": "ACT-03", "why": "x"})
        self.assert_restart_invalid(altered, "filed more than once")

    def test_restart_inventory_refuses_an_unsupported_row(self):
        altered = self.restart()
        altered["noWait"].append({"row": "DATA-07", "why": "x"})
        self.assert_restart_invalid(altered, "DATA-07: not a process-execution row")

    def test_a_row_that_becomes_supported_must_be_filed(self):
        data = deepcopy(self.data)
        next(r for r in data["requirements"] if r["id"] == "DATA-07")["implementation"] = "partial"
        self.assert_restart_invalid(self.restart(), r"rows not filed: \['DATA-07'\]", data)

    def test_restart_evidence_must_exist(self):
        altered = self.restart()
        altered["waits"][0]["continues"].append("engine/engine_test.go:TestNoSuchRestart")
        self.assert_restart_invalid(altered, "missing test")

    def test_restart_checkpoint_must_be_in_the_table(self):
        altered = self.restart()
        altered["waits"][0]["checkpoints"].append("no-such-checkpoint")
        self.assert_restart_invalid(altered, "no such checkpoint")

    def test_a_restart_gap_must_say_what_is_missing(self):
        # The inventory may have no gap left, so the test makes one: a row without a
        # continuing test or checkpoint, and without a note.
        altered = self.restart()
        gap = altered["waits"][0]
        gap["continues"], gap["checkpoints"] = [], []
        gap.pop("note", None)
        self.assert_restart_invalid(altered, "a gap must say what is missing")

    def test_a_restart_family_must_be_known_and_used(self):
        altered = self.restart()
        altered["waits"][0]["families"] = ["no-such-family"]
        self.assert_restart_invalid(altered, "families missing, duplicate or unknown")
        altered = self.restart()
        altered["families"].append({"id": "unused", "waitsAt": "x"})
        self.assert_restart_invalid(altered, "families no row uses")

    def test_a_row_without_a_wait_says_why(self):
        altered = self.restart()
        altered["noWait"][0]["why"] = " "
        self.assert_restart_invalid(altered, "no reason it holds no wait")

    def test_a_test_cannot_both_continue_and_only_restore(self):
        altered = self.restart()
        w = next(w for w in altered["waits"] if w["continues"])
        w["restores"].append(w["continues"][0])
        self.assert_restart_invalid(altered, "both continues and only restores")

if __name__ == "__main__":
    unittest.main()
