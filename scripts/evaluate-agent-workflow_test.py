"""Offline regression tests for the evaluation runner's measurement gates."""
import contextlib
import importlib.util
import io
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import Mock, patch


spec = importlib.util.spec_from_file_location(
    "runner", Path(__file__).with_name("evaluate-agent-workflow.py")
)
runner = importlib.util.module_from_spec(spec)
spec.loader.exec_module(runner)


class EvaluationTest(unittest.TestCase):
    def test_slowdown_is_not_rounded_into_the_budget(self):
        def invoke(binary, *args, **kwargs):
            return b"", 0, 100 if binary == "old" else 105.001

        with tempfile.TemporaryDirectory() as work, patch.object(runner, "invoke", invoke):
            root = Path(work)
            source = root / "example.go"
            source.write_bytes(b"package example\n")
            timings, equal = runner.benchmark(root, {"old": "old", "new": "new"}, source, 4, False)
            self.assertEqual(source.read_bytes(), b"package example\n")
        self.assertTrue(equal)
        for metrics in timings.values():
            self.assertGreater(metrics["delta_pct"], 5)

    def test_preview_selects_first_displayed_row(self):
        calls = []

        def invoke(binary, root, command, *args):
            calls.append((command, args))
            if "-format=json" in args:
                return b'[{"fingerprint":"aaaa0000"}]', 1, 0
            if "-format=agent" in args:
                (root.parent / "review.json").write_bytes(b"{}")
                return b"omitted=0\nbbbb1234 warning\n", 1, 0
            return b"detail", 0, 1

        class Encoding:
            @staticmethod
            def encode_ordinary(text):
                return text.split()

        with tempfile.TemporaryDirectory() as work, patch.object(runner, "invoke", invoke):
            (Path(work) / "module").mkdir()
            _, sizes, _ = runner.review("cli", Path(work) / "module", Encoding())
        self.assertEqual(calls[-1][1][0], "bbbb1234")
        self.assertEqual(sizes["preview_tokens"], 3)
        self.assertEqual(sizes["investigation_tokens"], 4)

    def test_qualification(self):
        with tempfile.TemporaryDirectory() as work:
            binary = Path(work) / "cli"
            binary.write_bytes(b"fixture")
            argv = ["evaluate", str(binary), str(binary), "sample",
                    "--max-load", "2", "--max-slowdown", "5"]
            sample = dict(json_equal=True, exits_equal=True, default_equal=True,
                          timings_ms={"cold": {"delta_pct": 5}})
            with (patch("sys.argv", argv), patch.dict("os.environ"),
                  patch.object(runner.os, "getloadavg", create=True) as load,
                  patch.object(runner.subprocess, "check_output", return_value="go"),
                  patch.object(runner, "evaluate", return_value=sample) as evaluate):
                load.return_value = (3, 0, 0)
                with self.assertRaisesRegex(SystemExit, "idle host"):
                    runner.main()
                evaluate.assert_not_called()
                load.return_value = (1, 0, 0)
                with contextlib.redirect_stdout(io.StringIO()):
                    self.assertEqual(runner.main(), 0)
                sample["timings_ms"]["cold"]["delta_pct"] = 6
                output = io.StringIO()
                with contextlib.redirect_stdout(output):
                    self.assertEqual(runner.main(), 1)
                self.assertEqual(json.loads(output.getvalue())["regressions"],
                                 [["sample", "cold", 6]])
                sample["timings_ms"]["cold"]["delta_pct"] = 0
                sample["new"] = {"preview_tokens": 201}
                argv.extend(["--max-preview-tokens", "200"])
                tokenizer = Mock()
                tokenizer.get_encoding.return_value.name = "o200k_base"
                output = io.StringIO()
                with (patch.dict("sys.modules", {"tiktoken": tokenizer}),
                      contextlib.redirect_stdout(output)):
                    self.assertEqual(runner.main(), 1)
                self.assertEqual(json.loads(output.getvalue())["regressions"],
                                 [["sample", "preview_tokens", 201]])

    def test_mid_run_load_failure_retains_completed_measurements(self):
        sample = dict(json_equal=True, exits_equal=True, default_equal=True, timings_ms={})
        for reading, observed in [((2.01, 0, 0), 2.01), (OSError(), None), ((float("nan"), 0, 0), None)]:
            with self.subTest(reading=reading):
                argv = ["evaluate", __file__, __file__, "one", "two", "--max-load", "2"]
                output, errors = io.StringIO(), io.StringIO()
                with (patch("sys.argv", argv), patch.dict("os.environ"),
                      patch.object(runner.os, "getloadavg", create=True, side_effect=[(2, 0, 0), reading]),
                      patch.object(runner.subprocess, "check_output", return_value="go"),
                      patch.object(runner, "evaluate", return_value=sample) as evaluate,
                      contextlib.redirect_stdout(output), contextlib.redirect_stderr(errors)):
                    self.assertEqual(runner.main(), 1)
                evaluate.assert_called_once()
                report = json.loads(output.getvalue())
                self.assertEqual(report["samples"], {"one": sample})
                self.assertEqual(report["regressions"], [["one", "load_1m", observed]])
                self.assertIn("idle host", errors.getvalue())


if __name__ == "__main__":
    unittest.main()
