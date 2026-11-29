import contextlib
import io
import os
import plistlib
import runpy
import stat
import subprocess
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch


class StaleDrainScheduleTest(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name)
        self.namespace = runpy.run_path(str(Path(__file__).with_name("stale-drain.py")))
        self.label = self.namespace["LABEL"]
        self.path = self.root / (self.label + ".plist")
        self.domain = f"gui/{os.getuid()}"
        self.prior = plistlib.dumps({"Label": self.label, "StartCalendarInterval": {"Weekday": 0}})
        self.loaded = None
        self.loaded_bytes = None
        self.edited = None
        self.link_to = None
        self.bootstrap_count = 0
        self.bootout_count = 0
        self.fail_probe = False
        self.fail_bootout = False
        self.partial_bootstrap = False
        self.error = io.StringIO()

    def command(self, args, **kwargs):
        self.assertEqual(args[0], "launchctl")
        operation = args[1]
        if operation == "print":
            self.assertEqual(args[2], self.domain + "/" + self.label)
            if self.fail_probe:
                return subprocess.CompletedProcess(args, 112, "", "fixture domain unavailable")
            if self.loaded is None:
                return subprocess.CompletedProcess(args, 113, "", "Could not find service")
            return subprocess.CompletedProcess(args, 0, f"    path = {self.loaded}\n", "")
        if operation == "bootout":
            self.bootout_count += 1
            self.assertEqual(args[2], self.domain + "/" + self.label)
            if self.fail_bootout:
                return subprocess.CompletedProcess(args, 9, "", "fixture bootout failed")
            self.loaded = self.loaded_bytes = None
            return subprocess.CompletedProcess(args, 0, "", "")
        self.assertEqual(operation, "bootstrap")
        self.assertEqual(args[2], self.domain)
        path = Path(args[3])
        self.bootstrap_count += 1
        if self.bootstrap_count == 1:
            self.assertEqual(path, self.path)
            if self.partial_bootstrap:
                self.loaded = path
                self.loaded_bytes = path.read_bytes()
            if self.link_to:
                self.path.unlink()
                self.path.symlink_to(self.link_to)
            if self.edited:
                updated = self.root / "edited.plist"
                updated.write_bytes(self.edited)
                updated.replace(self.path)
            return subprocess.CompletedProcess(args, 5, "", "fixture bootstrap failed")
        self.loaded = path
        self.loaded_bytes = path.read_bytes()
        return subprocess.CompletedProcess(args, 0, "", "")

    def write_prior(self, loaded):
        self.path.write_bytes(self.prior)
        self.path.chmod(0o640)
        if loaded:
            self.loaded = self.path
            self.loaded_bytes = self.prior

    def run_schedule(self):
        command = self.namespace["install_schedule"]
        with patch.dict(command.__globals__, {"plist_path": lambda: str(self.path),
                                                "compound_home": lambda _: str(self.root)}):
            with patch.object(subprocess, "run", self.command), contextlib.redirect_stderr(self.error):
                return command(1, 4, 20)

    def test_failed_replacement_restores_prior_file_and_loaded_service(self):
        self.write_prior(loaded=True)
        self.assertEqual(self.run_schedule(), 1)
        self.assertEqual(self.path.read_bytes(), self.prior)
        self.assertEqual(stat.S_IMODE(self.path.stat().st_mode), 0o640)
        self.assertEqual(self.loaded, self.path)
        self.assertEqual(self.loaded_bytes, self.prior)
        self.assertEqual((self.bootout_count, self.bootstrap_count), (1, 2))

    def test_failed_replacement_keeps_unloaded_plist_unloaded(self):
        self.write_prior(loaded=False)
        self.assertEqual(self.run_schedule(), 1)
        self.assertEqual(self.path.read_bytes(), self.prior)
        self.assertIsNone(self.loaded)
        self.assertEqual((self.bootout_count, self.bootstrap_count), (0, 1))

    def test_failed_first_load_removes_owned_plist_and_partially_loaded_service(self):
        self.partial_bootstrap = True
        self.assertEqual(self.run_schedule(), 1)
        self.assertFalse(self.path.exists())
        self.assertIsNone(self.loaded)
        self.assertEqual((self.bootout_count, self.bootstrap_count), (1, 1))

    def test_failed_bootstrap_preserves_intervening_edit_and_reloads_frozen_definition(self):
        self.write_prior(loaded=True)
        self.edited = plistlib.dumps({"Label": self.label, "StartCalendarInterval": {"Weekday": 4}})
        self.assertEqual(self.run_schedule(), 1)
        self.assertEqual(self.path.read_bytes(), self.edited)
        self.assertNotEqual(self.loaded, self.path)
        self.assertEqual(self.loaded_bytes, self.prior)
        self.assertTrue(self.loaded.is_file())
        self.assertIn("preserved intervening change", self.error.getvalue())

    def test_replaced_symlink_is_preserved_and_prior_service_reloaded(self):
        self.write_prior(loaded=True)
        self.link_to = self.root / "operator-file.plist"
        self.link_to.write_text("operator-owned file")
        self.assertEqual(self.run_schedule(), 1)
        self.assertTrue(self.path.is_symlink())
        self.assertEqual(self.path.readlink(), self.link_to)
        self.assertEqual(self.link_to.read_text(), "operator-owned file")
        self.assertEqual(self.loaded_bytes, self.prior)

    def test_failed_bootout_preserves_prior_definition_and_loaded_state(self):
        self.write_prior(loaded=True)
        self.fail_bootout = True
        self.assertEqual(self.run_schedule(), 1)
        self.assertEqual(self.path.read_bytes(), self.prior)
        self.assertEqual(self.loaded, self.path)
        self.assertEqual((self.bootout_count, self.bootstrap_count), (1, 0))

    def test_ambiguous_service_probe_refuses_before_change(self):
        self.write_prior(loaded=True)
        self.fail_probe = True
        self.assertEqual(self.run_schedule(), 1)
        self.assertEqual(self.loaded, self.path)
        self.assertEqual(self.path.read_bytes(), self.prior)
        self.assertEqual((self.bootout_count, self.bootstrap_count), (0, 0))


if __name__ == "__main__":
    unittest.main()
