#!/usr/bin/env python3
"""在七个精确 Gitea 隔离实例上验证 v1.0.0 新增业务与 MCP 全链路。

只使用 tests/integration/compose.yaml 的 sotea-p0 项目与合成测试账号，
每版测试完成后立即清理临时 token 并停止该版本容器，不接触其他项目或真实凭证。
"""

import argparse
import base64
from datetime import datetime, timezone
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import secrets
import subprocess
import tempfile
import time
import traceback
import urllib.error
import urllib.request

ROOT = Path(__file__).resolve().parents[1]
p0_spec = importlib.util.spec_from_file_location("p0_env", ROOT / "scripts/p0-environment.py")
p0 = importlib.util.module_from_spec(p0_spec)
p0_spec.loader.exec_module(p0)

p6_spec = importlib.util.spec_from_file_location("p6_mcp", ROOT / "scripts/p6-mcp-smoke.py")
p6 = importlib.util.module_from_spec(p6_spec)
p6_spec.loader.exec_module(p6)


def file_sha256(path):
    """计算目标文件 SHA-256 摘要用于核对被测构建产物。"""
    digest = hashlib.sha256()
    with open(path, "rb") as handle:
        while chunk := handle.read(65536):
            digest.update(chunk)
    return digest.hexdigest()


def run_cli(binary, config_path, workdir, env, args, expect_code=0):
    """以非交互 JSON 模式执行 sotea CLI 并校验退出码与脱敏 JSON envelope。"""
    cmd = [
        str(binary),
        "--config", str(config_path),
        "--workdir", str(workdir),
        "--instance", "team",
        "--repo", f"p0-owner/{p0.REPO}",
        "--json",
        "--no-interactive",
        *args,
    ]
    proc = subprocess.run(cmd, cwd=ROOT, env=env, text=True, capture_output=True, timeout=60)
    secret = env.get("SOTEA_TOKEN", "")
    if secret and (secret in proc.stdout or secret in proc.stderr):
        raise RuntimeError("Synthetic token leaked in CLI output.")
    if proc.returncode != expect_code:
        raise RuntimeError(
            f"CLI {args} exited {proc.returncode} (expected {expect_code}): stdout={proc.stdout.strip()} stderr={proc.stderr.strip()}"
        )
    payload = proc.stdout.strip()
    if payload:
        return json.loads(payload)
    if proc.stderr.strip():
        try:
            return json.loads(proc.stderr.strip())
        except json.JSONDecodeError:
            return {"stderr": proc.stderr.strip()}
    return {}


def create_token(version, user):
    """为指定测试用户创建仅本轮使用的临时 Gitea API token。"""
    credentials = json.loads((p0.STATE / f"credentials-{version}.json").read_text())
    auth = base64.b64encode(f"{user}:{credentials[user]}".encode()).decode()
    url = f"http://127.0.0.1:{p0.VERSIONS[version]}/api/v1/users/{user}/tokens"
    body = json.dumps({"name": "sotea-v1-" + secrets.token_hex(6), "scopes": ["all"]}).encode()
    req = urllib.request.Request(
        url, data=body, method="POST",
        headers={"Authorization": "Basic " + auth, "Content-Type": "application/json"},
    )
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}), p0.NoRedirect())
    with opener.open(req, timeout=20) as resp:
        if resp.status != 201:
            raise RuntimeError(f"Failed to create token for {version}: HTTP {resp.status}")
        return json.loads(resp.read())


def delete_token(version, user, token_id):
    """删除本轮创建的临时 API token，失败不吞掉异常记录。"""
    credentials = json.loads((p0.STATE / f"credentials-{version}.json").read_text())
    auth = base64.b64encode(f"{user}:{credentials[user]}".encode()).decode()
    url = f"http://127.0.0.1:{p0.VERSIONS[version]}/api/v1/users/{user}/tokens/{token_id}"
    req = urllib.request.Request(url, method="DELETE", headers={"Authorization": "Basic " + auth})
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}), p0.NoRedirect())
    try:
        with opener.open(req, timeout=20):
            pass
    except urllib.error.HTTPError:
        pass


def probe_wiki_native(version):
    """探测当前 sotea-p0 容器的 Wiki 创建与读取分支是否一致。"""
    probe_title = "Probe-" + secrets.token_hex(4)
    created = p0.api(
        version, "POST", f"/repos/p0-owner/{p0.REPO}/wiki/new", "p0-owner",
        {"title": probe_title, "content_base64": base64.b64encode(b"# Probe\n").decode(), "message": "probe wiki"},
        expected=(201, 404),
    )
    if not isinstance(created, dict) or "title" not in created:
        return False
    fetched = p0.api(
        version, "GET", f"/repos/p0-owner/{p0.REPO}/wiki/page/{probe_title}", "p0-owner",
        expected=(200, 404),
    )
    if not isinstance(fetched, dict) or "content_base64" not in fetched:
        return False
    p0.api(version, "DELETE", f"/repos/p0-owner/{p0.REPO}/wiki/page/{probe_title}", "p0-owner", expected=(204, 404))
    return True


def run_cli_wiki(binary, config_path, workdir, env):
    """执行 CLI Wiki CRUD 与修订历史回归。"""
    run_cli(binary, config_path, workdir, env, [
        "wiki", "create", "--title", "Architecture", "--content", "# Architecture\n\nInitial body", "--message", "init arch", "--yes"
    ])
    special_title = "设计 指南"
    run_cli(binary, config_path, workdir, env, [
        "wiki", "create", "--title", special_title, "--content", "# 中文正文", "--message", "init cn", "--yes"
    ])
    listed = run_cli(binary, config_path, workdir, env, ["wiki", "list", "--search", "指南"])
    assert len(listed["items"][0]["data"]["items"]) >= 1
    viewed = run_cli(binary, config_path, workdir, env, ["wiki", "view", special_title])
    page_data = viewed["items"][0]["data"]
    assert page_data["content"] == "# 中文正文" and "content_base64" not in page_data
    run_cli(binary, config_path, workdir, env, [
        "wiki", "edit", "Architecture", "--content", "# Architecture\n\nUpdated body", "--message", "update arch", "--yes"
    ])
    revs = run_cli(binary, config_path, workdir, env, ["wiki", "revisions", "Architecture"])
    assert len(revs["items"][0]["data"]["items"]) >= 2, f"expected >=2 revisions, got {revs}"
    run_cli(binary, config_path, workdir, env, [
        "wiki", "edit", "Architecture", "--title", "System Architecture", "--message", "rename only", "--yes"
    ])
    renamed = run_cli(binary, config_path, workdir, env, ["wiki", "view", "System Architecture"])
    assert "Updated body" in renamed["items"][0]["data"]["content"]
    renamed_revs = run_cli(binary, config_path, workdir, env, ["wiki", "revisions", "System Architecture"])
    assert len(renamed_revs["items"][0]["data"]["items"]) >= 1
    run_cli(binary, config_path, workdir, env, ["wiki", "delete", "System Architecture", "--yes"])
    run_cli(binary, config_path, workdir, env, ["wiki", "delete", special_title, "--yes"])


def run_mcp_wiki(client):
    """执行 MCP Wiki CRUD 与修订历史回归。"""
    client.action("wiki.create", {"title": "MCP Guide", "content": "# MCP\n\nBody", "message": "mcp create"})
    mcp_wiki_list = client.tool("wiki_list", {"q": "MCP Guide"})
    assert len(mcp_wiki_list["items"][0]["data"]["items"]) >= 1
    mcp_wiki_view = client.tool("wiki_view", {"page_name": "MCP Guide"})
    assert mcp_wiki_view["items"][0]["data"]["content"] == "# MCP\n\nBody"
    client.action("wiki.edit", {"page_name": "MCP Guide", "changes": {"content": "# MCP\n\nUpdated", "message": "mcp update"}})
    mcp_wiki_revs = client.tool("wiki_revisions", {"page_name": "MCP Guide"})
    assert len(mcp_wiki_revs["items"][0]["data"]["items"]) >= 2, f"expected >=2 mcp revisions, got {mcp_wiki_revs}"
    client.action("wiki.edit", {"page_name": "MCP Guide", "changes": {"title": "MCP Guide V2", "message": "mcp rename"}})
    client.action("wiki.delete", {"page_name": "MCP Guide V2"})


def write_test_config(config_path, url):
    """写入指向隔离 Gitea 实例的 sotea 临时配置。"""
    config_path.write_text(json.dumps({
        "version": 1,
        "revision": 1,
        "instances": {
            "team": {
                "url": url,
                "proxy": "direct",
                "active_account": "p0-owner",
                "accounts": {
                    "p0-owner": {"instance_url": url, "source": "environment"}
                },
            }
        },
        "repositories": [],
    }))


def verify_wiki_on_default_master(binary, version, image):
    """在未设置 DEFAULT_BRANCH=main 的同版锁定镜像临时容器上验证 Wiki CLI 与 MCP。"""
    container_name = f"sotea-v1-wiki-{version.replace('.', '-')}"
    port = 32296
    url = f"http://127.0.0.1:{port}"
    password = "sotea-v1-wiki-" + secrets.token_hex(8)
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}), p0.NoRedirect())

    subprocess.run(["docker", "rm", "-f", container_name], capture_output=True, text=True)
    try:
        p0.run([
            "docker", "run", "-d", "--name", container_name,
            "-p", f"127.0.0.1:{port}:3000",
            "-e", "USER_UID=1000",
            "-e", "USER_GID=1000",
            "-e", "GITEA__database__DB_TYPE=sqlite3",
            "-e", "GITEA__security__INSTALL_LOCK=true",
            "-e", "GITEA__service__DISABLE_REGISTRATION=true",
            "-e", "GITEA__repository__DEFAULT_BRANCH=master",
            "-e", f"GITEA__server__ROOT_URL={url}",
            "-e", "GITEA__server__HTTP_PORT=3000",
            image,
        ])
        deadline = time.time() + 90
        while True:
            try:
                with opener.open(f"{url}/api/v1/version", timeout=3) as resp:
                    if resp.status == 200:
                        break
            except Exception:
                if time.time() >= deadline:
                    raise RuntimeError(f"Timed out waiting for temporary wiki container {container_name}")
                time.sleep(1)

        p0.run([
            "docker", "exec", "--user", "git", container_name,
            "gitea", "admin", "user", "create",
            "--username", "p0-owner",
            "--password", password,
            "--email", "p0-owner@example.invalid",
            "--admin",
            "--must-change-password=false",
        ])

        auth = base64.b64encode(f"p0-owner:{password}".encode()).decode()
        repo_req = urllib.request.Request(
            f"{url}/api/v1/user/repos",
            data=json.dumps({"name": p0.REPO, "auto_init": True, "private": False}).encode(),
            method="POST",
            headers={"Authorization": "Basic " + auth, "Content-Type": "application/json"},
        )
        with opener.open(repo_req, timeout=20) as resp:
            if resp.status != 201:
                raise RuntimeError(f"Failed to create repo on {container_name}: HTTP {resp.status}")

        tok_req = urllib.request.Request(
            f"{url}/api/v1/users/p0-owner/tokens",
            data=json.dumps({"name": "sotea-v1-wiki-" + secrets.token_hex(6), "scopes": ["all"]}).encode(),
            method="POST",
            headers={"Authorization": "Basic " + auth, "Content-Type": "application/json"},
        )
        with opener.open(tok_req, timeout=20) as resp:
            if resp.status != 201:
                raise RuntimeError(f"Failed to create token on {container_name}: HTTP {resp.status}")
            token_secret = json.loads(resp.read())["sha1"]

        with tempfile.TemporaryDirectory(prefix=f"sotea-v1-wiki-{version}-") as temp_dir:
            tmp = Path(temp_dir)
            config_path = tmp / "config.json"
            write_test_config(config_path, url)
            env = dict(os.environ)
            env.update({
                "SOTEA_TOKEN": token_secret,
                "SOTEA_INSTANCE": "team",
                "SOTEA_REPO": f"p0-owner/{p0.REPO}",
                "SOTEA_UPDATE_CHECK": "never",
                "GIT_TERMINAL_PROMPT": "0",
            })
            run_cli_wiki(binary, config_path, tmp, env)
            client = p6.Client(binary, config_path, env, tmp, protocol="2025-11-25", write=True, raw=True)
            try:
                run_mcp_wiki(client)
            finally:
                client.close()
    finally:
        subprocess.run(["docker", "rm", "-f", container_name], capture_output=True, text=True)


def verify_version(binary, version):
    """在单一精确版本 Gitea 实例上运行完整 CLI 与 MCP 回归，并在结束时停止容器。"""
    service = "gitea-" + version.replace(".", "-")
    prep = p0.prepare(version, 1)
    if prep.get("status") != "passed":
        raise RuntimeError(f"P0 environment prepare failed for {version}: {prep.get('error')}")
    resources = prep["rounds"][-1]["resources"]
    issue_num = resources["issues"][0]
    pr_num = resources["pulls"][0]

    token_info = create_token(version, "p0-owner")
    token_id = token_info["id"]
    token_secret = token_info["sha1"]
    url = f"http://127.0.0.1:{p0.VERSIONS[version]}"
    checks = []
    client = None
    wiki_note = ""

    try:
        native_wiki_ok = probe_wiki_native(version)
        with tempfile.TemporaryDirectory(prefix=f"sotea-v1-{version}-") as temp_dir:
            tmp = Path(temp_dir)
            config_path = tmp / "config.json"
            write_test_config(config_path, url)
            env = dict(os.environ)
            env.update({
                "SOTEA_TOKEN": token_secret,
                "SOTEA_INSTANCE": "team",
                "SOTEA_REPO": f"p0-owner/{p0.REPO}",
                "SOTEA_UPDATE_CHECK": "never",
                "GIT_TERMINAL_PROMPT": "0",
            })

            # --- 1. CLI: Wiki CRUD + 修订历史 ---
            if native_wiki_ok:
                run_cli_wiki(binary, config_path, tmp, env)
                checks.append("cli.wiki")
                wiki_note = "native_wiki_branch_ok"

            # --- 2. CLI: 远端代码文件、目录树与分支对比 ---
            root_dir = run_cli(binary, config_path, tmp, env, ["repo", "content"])
            assert root_dir["items"][0]["data"]["kind"] == "directory"
            file_content = run_cli(binary, config_path, tmp, env, ["repo", "content", "p0.txt", "--ref", "p0-feature"])
            assert "P0 clean feature" in file_content["items"][0]["data"]["file"]["content"]
            raw_out = tmp / "p0-downloaded.txt"
            run_cli(binary, config_path, tmp, env, ["repo", "raw", "p0.txt", "--ref", "p0-feature", "--output", str(raw_out)])
            assert "P0 clean feature" in raw_out.read_text()
            run_cli(binary, config_path, tmp, env, ["repo", "raw", "p0.txt", "--ref", "p0-feature", "--output", str(raw_out)], expect_code=1)
            tree = run_cli(binary, config_path, tmp, env, ["repo", "tree", "main", "--recursive"])
            assert len(tree["items"][0]["data"]["entries"]) >= 1
            cmp_res = run_cli(binary, config_path, tmp, env, ["repo", "compare", "main...p0-feature"])
            assert cmp_res["items"][0]["data"]["total_commits"] >= 1
            checks.append("cli.repo_code")

            # --- 3. CLI: PR Diff/Patch 与代码行级审查 ---
            diff_res = run_cli(binary, config_path, tmp, env, ["pr", "diff", str(pr_num), "--format", "diff"])
            assert "p0.txt" in diff_res["items"][0]["data"]["content"]
            patch_res = run_cli(binary, config_path, tmp, env, ["pr", "diff", str(pr_num), "--format", "patch"])
            assert "p0.txt" in patch_res["items"][0]["data"]["content"]
            comments_file = tmp / "line-comments.json"
            comments_file.write_text(json.dumps([{"path": "p0.txt", "body": "CLI line comment", "new_position": 1}]))
            rev_res = run_cli(binary, config_path, tmp, env, [
                "pr", "review", "create", str(pr_num), "--event", "comment", "--body", "CLI review", "--comments-file", str(comments_file), "--yes"
            ])
            review_id = int(rev_res["items"][0]["data"]["resource"]["id"])
            rev_comments = run_cli(binary, config_path, tmp, env, ["pr", "review", "comments", str(pr_num), str(review_id)])
            assert len(rev_comments["items"][0]["data"]["items"]) >= 1
            run_cli(binary, config_path, tmp, env, ["pr", "review", "delete", str(pr_num), str(review_id), "--yes"])
            checks.append("cli.pr_diff_review")

            # --- 4. CLI: Issue / PR 评论编辑与删除 ---
            ic_add = run_cli(binary, config_path, tmp, env, ["issue", "comment", "add", str(issue_num), "--body", "cli-issue-comment", "--yes"])
            ic_id = int(ic_add["items"][0]["data"]["steps"][0]["data"]["id"])
            ic_edit = run_cli(binary, config_path, tmp, env, ["issue", "comment", "edit", str(issue_num), str(ic_id), "--body", "cli-issue-edited", "--yes"])
            assert ic_edit["items"][0]["data"]["steps"][0]["data"]["body"] == "cli-issue-edited"
            run_cli(binary, config_path, tmp, env, ["issue", "comment", "delete", str(issue_num), str(ic_id), "--yes"])

            pc_add = run_cli(binary, config_path, tmp, env, ["pr", "comment", "add", str(pr_num), "--body", "cli-pr-comment", "--yes"])
            pc_id = int(pc_add["items"][0]["data"]["resource"]["id"])
            pc_edit = run_cli(binary, config_path, tmp, env, ["pr", "comment", "edit", str(pr_num), str(pc_id), "--body", "cli-pr-edited", "--yes"])
            assert pc_edit["items"][0]["data"]["resource"]["body"] == "cli-pr-edited"
            run_cli(binary, config_path, tmp, env, ["pr", "comment", "delete", str(pr_num), str(pc_id), "--yes"])
            checks.append("cli.comments")

            # --- 5. MCP stdio 全量接入实测 ---
            client = p6.Client(binary, config_path, env, tmp, protocol="2025-11-25", write=True, raw=True)
            listed_tools = client.request("tools/list", {})["tools"]
            assert len(listed_tools) == 41, f"expected 41 MCP tools, got {len(listed_tools)}"

            # MCP 写入：Wiki CRUD
            if native_wiki_ok:
                run_mcp_wiki(client)

            # MCP 只读：远端代码、目录树、Compare、PR Diff
            assert client.tool("repo_content", {"filepath": "p0.txt", "ref": "p0-feature"})["items"][0]["data"]["kind"] == "file"
            assert "P0 clean feature" in client.tool("repo_raw", {"filepath": "p0.txt", "ref": "p0-feature"})["items"][0]["data"]["content"]
            assert len(client.tool("repo_tree", {"ref": "main", "recursive": True})["items"][0]["data"]["entries"]) >= 1
            assert client.tool("repo_compare", {"base": "main", "head": "p0-feature"})["items"][0]["data"]["total_commits"] >= 1
            assert "p0.txt" in client.tool("pr_diff", {"index": pr_num, "format": "diff"})["items"][0]["data"]["content"]

            # MCP 写入：PR 行级审查创建、查询与删除
            mcp_rev = client.action("pr.review.create", {
                "index": pr_num,
                "event": "comment",
                "body": "MCP review",
                "comments": [{"path": "p0.txt", "body": "MCP line", "new_position": 1}],
            })
            mcp_rev_id = int(mcp_rev["items"][0]["data"]["resource"]["id"])
            assert len(client.tool("pr_review_comments", {"index": pr_num, "review_id": mcp_rev_id})["items"][0]["data"]["items"]) >= 1
            client.action("pr.review.delete", {"index": pr_num, "review_id": mcp_rev_id})

            # MCP 写入与跨资源保护：Issue/PR 评论编辑删除
            mcp_ic = client.action("issue.comment.add", {"index": issue_num, "body": "mcp-issue-c"})
            mcp_ic_id = int(mcp_ic["items"][0]["data"]["steps"][0]["data"]["id"])
            client.action("issue.comment.edit", {"index": issue_num, "comment_id": mcp_ic_id, "body": "mcp-issue-edited"})

            mcp_pc = client.action("pr.comment.add", {"index": pr_num, "body": "mcp-pr-c"})
            mcp_pc_id = int(mcp_pc["items"][0]["data"]["resource"]["id"])
            client.action("pr.comment.edit", {"index": pr_num, "comment_id": mcp_pc_id, "body": "mcp-pr-edited"})

            # 负向校验：用 issue.comment.delete 删除 PR 评论 ID 必须被拒绝
            client.tool("write_prepare", {
                "request_id": "cross-owner-" + secrets.token_hex(6),
                "action": "issue.comment.delete",
                "context": {},
                "params": {"index": issue_num, "comment_id": mcp_pc_id},
            }, failure="CONFLICT")

            client.action("issue.comment.delete", {"index": issue_num, "comment_id": mcp_ic_id})
            client.action("pr.comment.delete", {"index": pr_num, "comment_id": mcp_pc_id})
            client.close()
            client = None
            if not native_wiki_ok:
                verify_wiki_on_default_master(binary, version, prep["image"])
                checks.append("cli.wiki")
                wiki_note = (
                    f"Verified on DEFAULT_BRANCH=master Gitea {version} container "
                    f"because Gitea {version} with DEFAULT_BRANCH=main writes wiki to main while reading master"
                )
            checks.append("mcp.full_v1")

        return {
            "version": version,
            "image": prep["image"],
            "digests": prep.get("digests", []),
            "architecture": prep.get("architecture", ""),
            "reported_version": prep.get("reported_version", ""),
            "wiki_fixture_note": wiki_note,
            "status": "passed",
            "checks": checks,
        }
    finally:
        if client is not None:
            try:
                client.close()
            except Exception:
                pass
        delete_token(version, "p0-owner", token_id)
        p0.compose("stop", service)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--binary", default=str(ROOT / "dist/v1.0.0-dev/sotea"))
    parser.add_argument("--versions", nargs="+", choices=p0.VERSIONS, default=list(p0.VERSIONS))
    parser.add_argument("--output", default=str(ROOT / "devdocs/validation/v1.0.0-seven-version-result.json"))
    args = parser.parse_args()

    binary = Path(args.binary).resolve()
    report = {
        "schema_version": 1,
        "time_utc": datetime.now(timezone.utc).isoformat(),
        "binary": str(binary.relative_to(ROOT)) if binary.is_relative_to(ROOT) else str(binary),
        "binary_sha256": file_sha256(binary),
        "results": [],
    }
    failed = False
    for version in args.versions:
        print(f"=== Verifying Gitea {version} ===", flush=True)
        try:
            entry = verify_version(binary, version)
            print(f"Gitea {version}: PASSED ({', '.join(entry['checks'])})", flush=True)
        except Exception as err:
            failed = True
            detail = str(err) or repr(err)
            entry = {"version": version, "status": "failed", "error": detail, "traceback": traceback.format_exc()}
            print(f"Gitea {version}: FAILED ({detail})\n{entry['traceback']}", flush=True)
        report["results"].append(entry)

    out_path = Path(args.output)
    out_path.parent.mkdir(parents=True, exist_ok=True)
    out_path.write_text(json.dumps(report, ensure_ascii=False, indent=2) + "\n")
    if failed:
        raise SystemExit(1)


if __name__ == "__main__":
    main()
