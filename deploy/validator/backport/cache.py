#!/usr/bin/env python3
"""Verify content-addressed build output before any runtime consumer reuses it."""
import hashlib
import io
import json
import os
import signal
from pathlib import Path
import subprocess
import sys
import tempfile
import zipfile

ENGINE = "hapiproject/hapi@sha256:08afec00897a5813b165ff2e8b03ca075986493518bd7a279b9f7c0b89de152f"
COMPILER = "eclipse-temurin:21.0.13.1_2-jdk-jammy@sha256:d8f38a1b0dd10ea48bfdd161614157d29ef6154ca86371446dcd54cadcda8faf"
JAR_ENTRY = "WEB-INF/lib/hapi-fhir-validation-9.0.0.jar"
CLASS_ENTRY = "org/hl7/fhir/common/hapi/validation/validator/ValidatorWrapper.class"
UTILITIES_JAR_ENTRY = "WEB-INF/lib/org.hl7.fhir.utilities-6.10.3.jar"
REGEX_PACKAGE = "org/hl7/fhir/utilities/regex/"
REGEX_CLASSES = tuple(REGEX_PACKAGE + name + ".class" for name in (
    "PrimitiveRegexes", "PrimitiveRegexes$PrimitiveMatcher", "RegexTimeout",
    "RegexTimeout$DeadlineCharSequence", "RegexTimeout$RegexTimeoutException"))
# 6.9.12 interruptible guard, which 7.0.3 dropped (6.10.3 no longer ships it either): no effective JAR may carry it.
REGEX_REMOVED_CLASS = REGEX_PACKAGE + "RegexTimeout$InterruptibleCharSequence.class"
# Tomcat: the effective WAR carries exactly these Tomcat JARs, stored, and its
# classpath.idx names exactly them; the HAPI FHIR 9.0.0 WAR's 11.0.22 JARs are replaced.
CLASSPATH_INDEX = "WEB-INF/classpath.idx"
TOMCAT_REPLACED = {
    "WEB-INF/lib/tomcat-embed-core-11.0.22.jar": "78cd7cd7c104b6b87142c1b0bd902e1ce005b0245c3cefa8a06759148947200b",
    "WEB-INF/lib/tomcat-embed-el-11.0.22.jar": "1b34c33b858c141df36c501b4d809e68036c406bca3671a86facae297917c7de",
    "WEB-INF/lib/tomcat-embed-websocket-11.0.22.jar": "210e0c7ab194a76cc7283df0be365276091b042369dae125fb477828ba67e922",
}
TOMCAT = {
    "WEB-INF/lib/tomcat-embed-core-11.0.25.jar": "282b65b9fe43647b1459c0df11101f8599a58de5832075acff485c3705ba4894",
    "WEB-INF/lib/tomcat-embed-el-11.0.25.jar": "5f84c660ff9a8f85b1c28e1ebe75bb2df486f2457d00257c823888a2e964a793",
    "WEB-INF/lib/tomcat-embed-websocket-11.0.25.jar": "7d05c8cac38f39e2e0ac6e6d7d0920823372b3f9dc4fac53aaea96727107601a",
}
SOURCES = {
    "linux/arm64": ("sha256:7462b2c2a0576f4b5fd55848b61b00635bfefa1fd5cfdd787cab5f8f1aea8a43", "cec623d1a1b74b205dba0edb8b5009733949db750fcb4b14dbc148fa9648415d", "410012797"),
    "linux/amd64": ("sha256:ae7c5abd7b6c6c34af4142ba28b2ccf47509a2de62447a513a5561d88d41fa69", "f79f6554b54bb28917d6b0f00396c6eb3f312de1d919c0966176b7fc22f226b5", "410012797"),
}
COMPILERS = {
    "linux/arm64": "sha256:44a2a331382456047c7a13f948847fb434b6b00ac03f4dceb28362fa386855df",
    "linux/amd64": "sha256:7b175f5978be1490586b15feee7e1ae02bf683435ff0d5ecad2f0449938ea604",
}


def digest(data):
    return hashlib.sha256(data).hexdigest()


def file_hash(path):
    if path.is_symlink() or not path.is_file():
        raise ValueError(f"missing or linked regular file: {path.name}")
    h = hashlib.sha256()
    with path.open("rb") as stream:
        for data in iter(lambda: stream.read(1024 * 1024), b""):
            h.update(data)
    return h.hexdigest()


def unique_object(pairs):
    result = {}
    for key, value in pairs:
        if key in result:
            raise ValueError(f"duplicate JSON field: {key}")
        result[key] = value
    return result


def read_json(path):
    file_hash(path)
    return json.loads(path.read_text(), object_pairs_hook=unique_object)


def canonical(value):
    return (json.dumps(value, indent=2, sort_keys=True) + "\n").encode()


def hashes_identity(hashes):
    """BuildBackport's classesIdentity: name TAB sha256 lines, in name order."""
    return digest("".join(f"{name}\t{value}\n" for name, value in sorted(hashes.items())).encode())


def build_key(provenance):
    return digest(canonical({k: v for k, v in provenance.items() if k != "build_key" and not k.startswith("output_")}))


def expected_fields(source, platform, compiler_platform):
    if platform not in SOURCES or compiler_platform not in COMPILERS:
        raise ValueError("unsupported HAPI or compiler platform")
    child, war, size = SOURCES[platform]
    return {
        "format": "validator-backport-v2", "upstream_image": ENGINE,
        "hapi_source_platform": platform, "hapi_source_child": child,
        "input_war_sha256": war, "input_war_size": size,
        "input_jar_sha256": "1d48499aa086c09c594f46cf6996dce3f81f4b78e534ad9b106b745bd279bb71",
        "input_class_sha256": "b7055a835c7fdae7b3e6834d63743b912394fa631feda3bde015c3f8ed1edf0c",
        "input_utilities_jar_sha256": "d0f6d2f26182d28dfe7f9b222bdb79fc497a3d0439586ebb79016f4d6d44d91d",
        "input_regex_classes_sha256": "ba9dd4510e08472b7670e360a3e9198373c8cd0c2646626d10488cd770346801",
        "upstream_source_sha256": file_hash(source / "upstream/ValidatorWrapper.java"),
        "regex_timeout_source_sha256": file_hash(source / "upstream/RegexTimeout.java"),
        "primitive_regexes_source_sha256": file_hash(source / "upstream/PrimitiveRegexes.java"),
        "patched_source_sha256": file_hash(source / "src/ValidatorWrapper.java"),
        "source_manifest_sha256": file_hash(source / "provenance.json"),
        "builder_sha256": file_hash(source / "BuildBackport.java"),
        "compiler_image": COMPILER, "compiler_platform": compiler_platform,
        "compiler_platform_digest": COMPILERS[compiler_platform], "compiler_runtime": "21.0.13.1+2-LTS",
        "java_class_major": "61", "changed_jar_entry": CLASS_ENTRY, "changed_war_entry": JAR_ENTRY,
        "changed_utilities_war_entry": UTILITIES_JAR_ENTRY,
        "replaced_tomcat_jars_sha256": hashes_identity(TOMCAT_REPLACED),
        "tomcat_jars_sha256": hashes_identity(TOMCAT),
        "changed_classpath_index_entry": CLASSPATH_INDEX,
    }


def request(source, platform, compiler_platform):
    expected = expected_fields(source, platform, compiler_platform)
    inventory = {}
    for path in sorted(source.rglob("*")):
        if "__pycache__" in path.parts or path.suffix == ".pyc":
            continue
        if path.is_symlink():
            raise ValueError("source symlinks are not build inputs")
        if path.is_file():
            inventory[path.relative_to(source).as_posix()] = file_hash(path)
    identity = {"format": "backport-cache-v1", "inputs": expected, "source_files": inventory}
    return identity | {"key": digest(canonical(identity))}


def zip_member(archive, name):
    names = archive.namelist()
    if len(names) != len(set(names)) or name not in names:
        raise ValueError("duplicate or missing archive member")
    return archive.read(name)


def classes_identity(archive, names):
    return digest("".join(f"{name}\t{digest(zip_member(archive, name))}\n" for name in sorted(names)).encode())


def verify_tomcat(archive):
    """Exactly the pinned Tomcat JARs, stored, ahead of every WEB-INF/lib-provided JAR in archive
    order (the launcher reads nested JARs in that order, and Tomcat's servlet classes must win over
    the servlet API jar there), and classpath.idx naming exactly them."""
    order = archive.namelist()
    provided = [i for i, name in enumerate(order) if name.startswith("WEB-INF/lib-provided/")]
    for name in TOMCAT:
        if provided and name in order and order.index(name) > provided[0]:
            raise ValueError("a pinned Tomcat JAR comes after a lib-provided JAR: " + name)
    for name in archive.namelist():
        if "tomcat-embed-" in name and name not in TOMCAT:
            raise ValueError("a Tomcat JAR other than the pinned set remains: " + name)
    for name, pin in TOMCAT.items():
        if name not in archive.namelist() or archive.getinfo(name).compress_type != zipfile.ZIP_STORED or digest(zip_member(archive, name)) != pin:
            raise ValueError("pinned Tomcat JAR missing, changed or not stored: " + name)
    named = [line for line in zip_member(archive, CLASSPATH_INDEX).decode().split("\n") if "tomcat-embed-" in line]
    if sorted(named) != sorted(f'- "{name}"' for name in TOMCAT):
        raise ValueError("classpath.idx names Tomcat JARs other than the pinned set: " + ", ".join(named))


def verify_effective_war(war, outputs):
    """The WAR's two nested JARs, the classes inside them and its Tomcat JARs are the qualified ones."""
    with zipfile.ZipFile(war) as archive:
        verify_tomcat(archive)
        nested = zip_member(archive, JAR_ENTRY)
        utilities = zip_member(archive, UTILITIES_JAR_ENTRY)
        if archive.getinfo(JAR_ENTRY).compress_type != zipfile.ZIP_STORED or digest(nested) != outputs["output_jar_sha256"]:
            raise ValueError("effective nested JAR identity or compression changed")
        if archive.getinfo(UTILITIES_JAR_ENTRY).compress_type != zipfile.ZIP_STORED or digest(utilities) != outputs["output_utilities_jar_sha256"]:
            raise ValueError("effective utilities JAR identity or compression changed")
    with zipfile.ZipFile(io.BytesIO(nested)) as archive:
        if digest(zip_member(archive, CLASS_ENTRY)) != outputs["output_class_sha256"]:
            raise ValueError("effective class identity changed")
    with zipfile.ZipFile(io.BytesIO(utilities)) as archive:
        if classes_identity(archive, REGEX_CLASSES) != outputs["output_regex_classes_sha256"]:
            raise ValueError("effective regex class identity changed")
        if REGEX_REMOVED_CLASS in archive.namelist():
            raise ValueError("the replaced regex guard's class remains")


def verify_provenance(source, recorded, platform, compiler_platform):
    expected = expected_fields(source, platform, compiler_platform)
    outputs = read_json(source / "provenance.json").get("outputs", {}).get(platform)
    if not isinstance(outputs, dict) or set(outputs) != {"output_class_sha256", "output_jar_sha256", "output_regex_classes_sha256", "output_utilities_jar_sha256", "output_war_sha256"}:
        raise ValueError("source platform has no qualified output identities")
    if set(recorded) != set(expected) | set(outputs) | {"classpath_sha256", "build_key"}:
        raise ValueError("unexpected or missing build provenance fields")
    for key, value in (expected | outputs).items():
        if recorded.get(key) != value:
            raise ValueError(f"cache provenance mismatch: {key}")
    if recorded["build_key"] != build_key(recorded):
        raise ValueError("build key mismatch")
    return outputs


def verify(source, output, platform, compiler_platform):
    wanted = request(source, platform, compiler_platform)
    if read_json(output / "request.json") != wanted:
        raise ValueError("cache request inputs changed")
    recorded = read_json(output / "provenance.json")
    outputs = verify_provenance(source, recorded, platform, compiler_platform)
    file_hash(output / "complete")
    if (output / "complete").read_text() != recorded["build_key"] + "\n":
        raise ValueError("incomplete build")
    if file_hash(output / "classpath.sha256") != recorded["classpath_sha256"]:
        raise ValueError("classpath inventory changed")
    war = output / "main.war"
    jar = output / "hapi-fhir-validation-9.0.0.jar"
    utilities = output / "org.hl7.fhir.utilities-6.10.3.jar"
    if (file_hash(war) != outputs["output_war_sha256"] or file_hash(jar) != outputs["output_jar_sha256"]
            or file_hash(utilities) != outputs["output_utilities_jar_sha256"]):
        raise ValueError("cached output bytes changed")
    verify_effective_war(war, outputs)
    return recorded


def run_build(command, timeout=1200):
    def interrupted(signum, _frame):
        raise InterruptedError(f"build interrupted by signal {signum}")
    previous = signal.signal(signal.SIGTERM, interrupted)
    child = None
    try:
        child = subprocess.Popen(command, stdout=sys.stderr, stderr=sys.stderr, start_new_session=True)
        try:
            return child.wait(timeout=timeout)
        except subprocess.TimeoutExpired as error:
            raise TimeoutError("pinned build exceeded its execution bound") from error
    finally:
        # Ignore repeated terminal signals until the owned process group has stopped.
        handlers = {sig: signal.signal(sig, signal.SIG_IGN) for sig in (signal.SIGINT, signal.SIGTERM)}
        try:
            if child is not None and child.poll() is None:
                os.killpg(child.pid, signal.SIGTERM)
                try:
                    child.wait(timeout=10)
                except subprocess.TimeoutExpired:
                    os.killpg(child.pid, signal.SIGKILL)
                    child.wait()
        finally:
            signal.signal(signal.SIGINT, handlers[signal.SIGINT])
            signal.signal(signal.SIGTERM, previous)


TOMCAT_JARS_CONTEXT_PREFIX = "tomcat-jars=docker-image://"


def tomcat_jars_context():
    """The tomcat-jars build context from SHN_TOMCAT_JARS_CONTEXT, or None when unset.

    Unset, the build fetches the Tomcat jars itself, each against its pin. Set, it names an
    image by digest the build reads them from instead; BuildBackport checks the same pins.
    """
    value = os.environ.get("SHN_TOMCAT_JARS_CONTEXT", "")
    if not value:
        return None
    image = value[len(TOMCAT_JARS_CONTEXT_PREFIX):] if value.startswith(TOMCAT_JARS_CONTEXT_PREFIX) else ""
    name, _, digest = image.partition("@sha256:")
    if not name or "@" in name or len(digest) != 64 or any(c not in "0123456789abcdef" for c in digest):
        raise ValueError("SHN_TOMCAT_JARS_CONTEXT must be tomcat-jars=docker-image://<image>@sha256:<64 hex>")
    return value


def ensure(source, cache_root, platform):
    # BuildKit's target platform selects both source and compiler stages.
    wanted = request(source, platform, platform)
    cache_root.mkdir(parents=True, exist_ok=True)
    output = cache_root / wanted["key"]
    if output.exists():
        verify(source, output, platform, platform)
        return output
    lock = cache_root / (wanted["key"] + ".lock")
    lock.mkdir()  # A second writer fails; it cannot publish or remove another build.
    try:
        # Keep failed output and its log outside runtime assets for diagnosis.
        temporary = Path(tempfile.mkdtemp(prefix="build-", dir=cache_root))
        staging = temporary / "output"
        # The context is the source's parent, as for the validator image: the
        # same COPY and RUN, so one daemon compiles the WAR once for both.
        jars = tomcat_jars_context()
        command = ["docker", "build", "--platform", platform, "--progress", "plain",
                   "-f", str(source / "Dockerfile"),
                   *(["--build-context", jars] if jars else []),
                   "--output", f"type=local,dest={staging}", str(source.parent)]
        (temporary / "command.json").write_bytes(canonical(command))
        code = run_build(command)
        (temporary / "exit").write_text(str(code) + "\n")
        if code:
            raise RuntimeError(f"pinned backport build exit {code}; retained {temporary}")
        (staging / "request.json").write_bytes(canonical(wanted))
        verify(source, staging, platform, platform)
        staging.rename(output)
        return output
    finally:
        lock.rmdir()


if __name__ == "__main__":
    try:
        source = Path(__file__).resolve().parent
        if len(sys.argv) == 4 and sys.argv[1] == "ensure":
            print(ensure(source, Path(sys.argv[2]).resolve(), sys.argv[3]))
        elif len(sys.argv) == 3 and sys.argv[1] == "platform":
            output = Path(sys.argv[2])
            recorded = read_json(output / "provenance.json")
            platform = recorded.get("hapi_source_platform")
            verify(source, output, platform, recorded.get("compiler_platform"))
            print(platform)
        elif len(sys.argv) == 5 and sys.argv[1] == "verify":
            print(json.dumps(verify(source, Path(sys.argv[2]), sys.argv[3], sys.argv[4]), sort_keys=True))
        else:
            raise ValueError("usage: cache.py ensure CACHE_ROOT PLATFORM | verify OUTPUT HAPI_PLATFORM COMPILER_PLATFORM")
    except (OSError, ValueError, RuntimeError, zipfile.BadZipFile) as error:
        print(f"backport: {error}", file=sys.stderr)
        sys.exit(1)
