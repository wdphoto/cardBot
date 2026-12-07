#!/usr/bin/env python3
"""Process-level finite-command contract QA using only synthetic media/state."""

import json
import os
from pathlib import Path
import subprocess
import tempfile


ROOT = Path(__file__).resolve().parent.parent


def main():
    with tempfile.TemporaryDirectory(prefix="cardbot-finite-qa-") as raw:
        tmp = Path(raw).resolve()
        binary = tmp / "cardbot"
        subprocess.run(["go", "build", "-o", str(binary), "."], cwd=ROOT, check=True)
        home = tmp / "home"
        home.mkdir()
        fake_bin = tmp / "bin"
        fake_bin.mkdir()
        trace = tmp / "helper-trace"
        # Never invoke an actual OS/UI/login helper, even if startup regresses.
        for name in ("diskutil", "system_profiler", "osascript", "launchctl", "open", "ps", "udisksctl", "umount", "curl"):
            helper = fake_bin / name
            helper.write_text('#!/bin/sh\nprintf "%s\\n" "$0" >> "$FIXTURE_TRACE"\nexit 99\n')
            helper.chmod(0o700)
        env = {key: value for key, value in os.environ.items() if not key.startswith("CARDBOT_")}
        # Runtime network calls, if regressed, cannot reach the external host.
        env.update(HOME=str(home), XDG_CONFIG_HOME=str(home / "config"), CI="true",
                   TERM="dumb", NO_COLOR="1", PATH=str(fake_bin), FIXTURE_TRACE=str(trace),
                   HTTP_PROXY="http://127.0.0.1:1", HTTPS_PROXY="http://127.0.0.1:1",
                   http_proxy="http://127.0.0.1:1", https_proxy="http://127.0.0.1:1",
                   NO_PROXY="", no_proxy="")

        def run(*args, expected=0, machine=True):
            proc = subprocess.run([str(binary), *map(str, args)], cwd=tmp, env=env,
                                  stdin=subprocess.DEVNULL, capture_output=True, text=True, timeout=10)
            assert proc.returncode == expected, (args, proc.returncode, proc.stdout, proc.stderr)
            if expected:
                assert not proc.stdout, (args, proc.stdout)
                error = json.loads(proc.stderr) if machine else proc.stderr
                if machine:
                    assert error["exit_code"] == expected and error["message"], error
                return error
            assert not proc.stderr, (args, proc.stderr)
            return json.loads(proc.stdout) if machine else proc.stdout

        version = (ROOT / "VERSION").read_text().strip()
        assert run("--version", machine=False) == f"cardbot {version}\n"
        assert run("version", "--json")["version"] == version
        capabilities = run("help", "card", "copy", "--json")
        assert capabilities["command"] == "cardbot card copy"
        assert any(flag["name"] == "preview" for flag in capabilities["flags"])
        assert run("version", "--bad-option", "--json", expected=2)["code"] == "usage"
        assert run("version", "--timeout", "--json", expected=2, machine=False)
        assert run("config", "show", "--json")["config_status"] == "missing"

        card = tmp / "-Card "
        dcim = card / "DCIM" / "100NIKON"
        dcim.mkdir(parents=True)
        media = dcim / "A.MOV"
        media.write_bytes(b"synthetic movie")
        receipt = card / ".cardbot"
        receipt.write_text('{"$schema":"cardbot-dotfile-v2","copies":[]}')
        before = {media: media.read_bytes(), receipt: receipt.read_bytes()}
        dest = tmp / "Destination "
        r = run("card", "inspect", "--json", "--", card.name)
        assert r["card"]["path"] == str(card) and r["media"]["video_count"] == 1, r
        assert r["receipt"]["state"] == "readable" and not r["receipt"]["has_recorded_ingest"], r
        assert run("card", "inspect", tmp / "absent", "--json", expected=4)["code"] == "not_found"
        assert run("card", "inspect", tmp, "--json", expected=5)["code"] == "precondition_failed"
        assert run("card", "inspect", card, "--timeout=1ns", "--json", expected=1)["code"] == "timeout"
        assert run("card", "copy", card, "--json", expected=2)["code"] == "usage"
        assert run("card", "copy", card, "--preview", "--execute", "--json", expected=2)["code"] == "usage"
        plan = run("card", "copy", card, "-n", "--select", "videos", "--dest", dest, "--json")
        assert plan["totals"]["files_to_copy"] == 1 and plan["totals"]["bytes_required"] == len(before[media]), plan
        assert plan["files"][0]["action"] == "copy", plan
        assert Path(plan["files"][0]["destination_path"]).is_relative_to(dest), plan
        assert plan["files"][0]["source_path"] == str(media), plan
        assert not dest.exists() and not list(home.iterdir()), "read-only commands created state"
        assert all(path.read_bytes() == data for path, data in before.items()), "media/history modified"

        assert run("config", "setup", "--dest", dest, "--naming", "timestamp", "--json", expected=2)["code"] == "usage"
        assert not list(home.iterdir())
        env["CARDBOT_NAMING"] = "original"
        saved = run("config", "setup", "--dest", dest, "--naming", "timestamp", "--verify-mode", "full", "--yes", "--json")
        assert saved["saved"] and saved["naming_mode"] == "timestamp" and saved["verify_mode"] == "full", saved
        config_path = Path(saved["config_path"])
        raw_settings = config_path.read_bytes()
        effective = run("config", "show", "--json")
        assert effective["settings"]["naming"]["mode"] == "original" and effective["sources"]["naming.mode"] == "environment", effective
        assert json.loads(raw_settings)["naming"]["mode"] == "timestamp"
        assert config_path.read_bytes() == raw_settings and not dest.exists()

        empty = run("card", "copy", card, "--execute", "--select", "photos", "--dest", dest, "--json")
        assert empty["status"] == "empty" and empty["empty_reason"] == "no_matches" and empty["receipt_state"] == "not_written", empty
        assert not dest.exists() and receipt.read_bytes() == before[receipt]
        args = ("card", "copy", card, "--execute", "--select", "videos", "--dest", dest, "--verify-mode", "full", "--json")
        copied = run(*args)
        assert copied["status"] == "complete" and copied["files_copied"] == 1 and copied["receipt_state"] == "written", copied
        output = Path(plan["files"][0]["destination_path"])
        assert output.read_bytes() == before[media] and media.read_bytes() == before[media]
        repeated = run(*args)
        assert repeated["status"] == "complete" and repeated["files_copied"] == 0 and repeated["files_skipped"] == 1, repeated
        inspect = run("card", "inspect", card, "--json")
        assert inspect["receipt"]["entries"][0]["verification_method"] == "full", inspect
        output.write_bytes(b"unrelated")
        saved_receipt = receipt.read_bytes()
        assert run(*args, expected=5)["code"] == "precondition_failed"
        assert output.read_bytes() == b"unrelated" and receipt.read_bytes() == saved_receipt
        assert config_path.read_bytes() == raw_settings and media.read_bytes() == before[media]
        assert not list(dest.rglob("*.part"))
        assert not (home / ".cardbot").exists() and not (home / "Library" / "LaunchAgents").exists()
        assert not trace.exists(), "finite commands invoked a host helper"
        print("Synthetic finite CLI QA passed (version/help, errors, settings, inspection, preview, execution)")


if __name__ == "__main__":
    main()
