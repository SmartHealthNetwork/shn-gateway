import importlib.util
import os
from pathlib import Path
import sys
import tempfile
import time
import unittest
sys.dont_write_bytecode = True
spec = importlib.util.spec_from_file_location("cache", Path(__file__).parents[1] / "cache.py")
cache = importlib.util.module_from_spec(spec)
spec.loader.exec_module(cache)


class BuildProcessTest(unittest.TestCase):
    def test_actual_exit(self):
        self.assertEqual(cache.run_build([sys.executable, "-c", "raise SystemExit(17)"], 10), 17)

    def test_timeout_stops_and_joins_group(self):
        with tempfile.TemporaryDirectory() as directory:
            marker = Path(directory) / "writes"
            program = "import time,pathlib; p=pathlib.Path(" + repr(str(marker)) + "); " \
                "exec('while True:\\n with p.open(\\\"a\\\") as f: f.write(\\\"x\\\")\\n time.sleep(0.01)')"
            with self.assertRaises(TimeoutError):
                cache.run_build([sys.executable, "-c", program], 0.15)
            size = marker.stat().st_size
            time.sleep(0.08)
            self.assertEqual(marker.stat().st_size, size)



class TomcatJarsContextTest(unittest.TestCase):
    """SHN_TOMCAT_JARS_CONTEXT: unset, the build fetches the jars itself; set, it names an image by digest."""
    REPO = "ghcr.io/smarthealthnetwork/" + "shn-tomcat-jars"
    IMAGE = REPO + "@sha256:" + "e" * 64

    def setUp(self):
        saved = os.environ.pop("SHN_TOMCAT_JARS_CONTEXT", None)
        self.addCleanup(lambda: os.environ.pop("SHN_TOMCAT_JARS_CONTEXT", None) if saved is None
                        else os.environ.__setitem__("SHN_TOMCAT_JARS_CONTEXT", saved))

    def test_unset_and_valid(self):
        self.assertIsNone(cache.tomcat_jars_context())
        os.environ["SHN_TOMCAT_JARS_CONTEXT"] = "tomcat-jars=docker-image://" + self.IMAGE
        self.assertEqual(cache.tomcat_jars_context(), "tomcat-jars=docker-image://" + self.IMAGE)

    def test_refusals(self):
        for value in ("tomcat-jars=" + self.IMAGE,                                   # not a docker-image context
                      "tomcat-jars=/some/dir",                                       # a local directory
                      "other=docker-image://" + self.IMAGE,                          # another context name
                      "tomcat-jars=docker-image://" + self.REPO + ":11.0.25",       # a tag
                      "tomcat-jars=docker-image://ghcr.io/x@sha256:" + "e" * 63,     # a short digest
                      "tomcat-jars=docker-image://ghcr.io/x@sha256:" + "E" * 64,     # upper-case hex
                      "tomcat-jars=docker-image://ghcr.io/x@sha512:" + "e" * 64,     # not sha256
                      "tomcat-jars=docker-image://a@b@sha256:" + "e" * 64,           # two digests
                      "tomcat-jars=docker-image://@sha256:" + "e" * 64):             # no image name
            os.environ["SHN_TOMCAT_JARS_CONTEXT"] = value
            with self.subTest(value=value), self.assertRaises(ValueError):
                cache.tomcat_jars_context()

    def test_build_command_passes_it_only_when_set(self):
        commands = []
        def fake_build(command, *args):
            commands.append(command)
            return 1
        saved = cache.run_build, cache.request
        self.addCleanup(lambda: (setattr(cache, "run_build", saved[0]), setattr(cache, "request", saved[1])))
        cache.run_build = fake_build
        cache.request = lambda source, hapi, compiler: {"key": "k"}
        with tempfile.TemporaryDirectory() as directory:
            source = Path(directory) / "backport"
            for value in (None, "tomcat-jars=docker-image://" + self.IMAGE):
                if value: os.environ["SHN_TOMCAT_JARS_CONTEXT"] = value
                with self.subTest(value=value), self.assertRaises(RuntimeError):
                    cache.ensure(source, Path(directory) / ("cache-" + str(bool(value))), "linux/amd64")
        self.assertNotIn("--build-context", commands[0])
        i = commands[1].index("--build-context")
        self.assertEqual(commands[1][i + 1], "tomcat-jars=docker-image://" + self.IMAGE)
        self.assertLess(i, commands[1].index(str(source.parent)))


if __name__ == "__main__": unittest.main()
