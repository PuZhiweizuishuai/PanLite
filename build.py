#!/usr/bin/env python3
"""PanLite 跨平台构建脚本（仅使用 Python 标准库）。

用法（在任意目录执行均可）：
    python build.py                    # 构建前端 + 三平台单二进制（默认版本取 web/package.json）
    python build.py --skip-web         # 跳过前端构建，仅编译 Go 二进制（复用 backend/web/dist）
    python build.py --target linux-x64 # 仅构建指定平台（可重复或逗号分隔，支持 all）
    python build.py --skip-web --target windows-x64,linux-x64
    python build.py --version 1.2.0    # 指定版本号（同时写入文件名、--version 输出与构建信息）
    python build.py --clean            # 先清空 dist/ 再构建

产物输出到仓库根目录 dist/：
    panlite-v<version>-windows-x64.exe
    panlite-v<version>-linux-x64
    panlite-v<version>-linux-arm64
    SHA256SUMS
    BUILD-INFO.json
"""

from __future__ import annotations

import argparse
import datetime as dt
import hashlib
import json
import os
import shutil
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent
WEB_DIR = ROOT / "web"
BACKEND_DIR = ROOT / "backend"
DIST_DIR = ROOT / "dist"
WEB_DIST_DIR = BACKEND_DIR / "web" / "dist"

# (文件名标签, GOOS, GOARCH, 可执行文件后缀)
TARGETS = [
    ("windows-x64", "windows", "amd64", ".exe"),
    ("linux-x64", "linux", "amd64", ""),
    ("linux-arm64", "linux", "arm64", ""),
]

IS_WINDOWS = os.name == "nt"


def configure_stdio() -> None:
    for stream in (sys.stdout, sys.stderr):
        try:
            stream.reconfigure(encoding="utf-8", errors="replace")  # type: ignore[attr-defined]
        except Exception:
            pass


def run(cmd: list[str], cwd: Path, env: dict[str, str] | None = None) -> None:
    printable = " ".join(str(part) for part in cmd)
    print(f"  $ {printable}")
    subprocess.run(cmd, cwd=str(cwd), env=env, check=True)


def find_pnpm() -> str:
    candidates = ["pnpm.cmd", "pnpm.exe", "pnpm"] if IS_WINDOWS else ["pnpm"]
    for name in candidates:
        resolved = shutil.which(name)
        if resolved:
            return resolved
    raise SystemExit("错误：未找到 pnpm，请先安装 Node 22+ 与 pnpm 9+（corepack enable pnpm）。")


def build_frontend() -> None:
    print("[1/3] 构建前端（Vite → backend/web/dist，含 Vditor 自托管资源）")
    pnpm = find_pnpm()
    if IS_WINDOWS and pnpm.lower().endswith((".cmd", ".bat")):
        cmd = [os.environ.get("COMSPEC", "cmd.exe"), "/c", pnpm, "build"]
    else:
        cmd = [pnpm, "build"]
    run(cmd, WEB_DIR)


def ensure_frontend_dist() -> None:
    required = [
        WEB_DIST_DIR / "index.html",
        WEB_DIST_DIR / "vditor" / "dist" / "index.min.js",
    ]
    missing = [str(path.relative_to(ROOT)) for path in required if not path.is_file()]
    if missing:
        raise SystemExit(
            "错误：缺少前端构建产物：" + "、".join(missing) + "。请去掉 --skip-web 先构建前端。"
        )


def read_package_version() -> str:
    pkg_file = WEB_DIR / "package.json"
    try:
        data = json.loads(pkg_file.read_text(encoding="utf-8"))
        version = str(data.get("version", "")).strip()
        if version:
            return version
    except (OSError, json.JSONDecodeError) as exc:
        print(f"警告：读取 {pkg_file} 版本失败：{exc}", file=sys.stderr)
    return "0.0.0"


def normalize_version(raw: str) -> str:
    version = raw.strip()
    if version.startswith(("v", "V")):
        version = version[1:]
    if not version:
        raise SystemExit("错误：版本号不能为空。")
    return version


def detect_commit() -> str:
    if not (ROOT / ".git").exists():
        return "unknown"
    try:
        result = subprocess.run(
            ["git", "rev-parse", "--short", "HEAD"],
            cwd=str(ROOT),
            capture_output=True,
            text=True,
            check=False,
        )
        commit = result.stdout.strip()
        if result.returncode == 0 and commit:
            return commit
        return "uncommitted"
    except OSError:
        return "unknown"


def sha256_file(path: Path) -> str:
    digest = hashlib.sha256()
    with path.open("rb") as fh:
        for chunk in iter(lambda: fh.read(1024 * 1024), b""):
            digest.update(chunk)
    return digest.hexdigest()


def go_env(goos: str, goarch: str) -> dict[str, str]:
    env = os.environ.copy()
    env["GOOS"] = goos
    env["GOARCH"] = goarch
    env["CGO_ENABLED"] = "0"  # 纯 Go（glebarez/sqlite），交叉编译无需 C 工具链
    return env


def build_binary(
    version: str, commit: str, build_time: str, targets: list[tuple[str, str, str, str]]
) -> list[dict[str, object]]:
    print(f"[2/3] 交叉编译单二进制（版本 {version}，commit {commit}）")
    DIST_DIR.mkdir(parents=True, exist_ok=True)
    ldflags = " ".join(
        [
            "-s",
            "-w",
            f"-X panlite/internal/version.Version={version}",
            f"-X panlite/internal/version.Commit={commit}",
            f"-X panlite/internal/version.BuildTime={build_time}",
        ]
    )

    results: list[dict[str, object]] = []
    for label, goos, goarch, suffix in targets:
        filename = f"panlite-v{version}-{label}{suffix}"
        output = DIST_DIR / filename
        if output.exists():
            output.unlink()
        print(f"  → {label} (GOOS={goos}, GOARCH={goarch})")
        run(
            [
                "go",
                "build",
                "-trimpath",
                "-ldflags",
                ldflags,
                "-o",
                str(output),
                "./cmd/panlite",
            ],
            cwd=BACKEND_DIR,
            env=go_env(goos, goarch),
        )
        if not output.is_file():
            raise SystemExit(f"错误：未生成预期产物 {output}")
        size = output.stat().st_size
        digest = sha256_file(output)
        results.append(
            {
                "target": label,
                "goos": goos,
                "goarch": goarch,
                "file": filename,
                "size": size,
                "sha256": digest,
            }
        )
    return results


def load_existing_artifacts(version: str) -> list[dict[str, object]]:
    info_path = DIST_DIR / "BUILD-INFO.json"
    if not info_path.is_file():
        return []
    try:
        data = json.loads(info_path.read_text(encoding="utf-8"))
    except (OSError, json.JSONDecodeError):
        return []
    if not isinstance(data, dict) or data.get("version") != version:
        return []
    artifacts = data.get("artifacts")
    if not isinstance(artifacts, list):
        return []
    valid_targets = {target[0] for target in TARGETS}
    kept: list[dict[str, object]] = []
    for item in artifacts:
        if not isinstance(item, dict):
            continue
        target = item.get("target")
        filename = item.get("file")
        if (
            isinstance(target, str)
            and target in valid_targets
            and isinstance(filename, str)
            and (DIST_DIR / filename).is_file()
        ):
            kept.append(item)
    return kept


def write_metadata(
    version: str,
    commit: str,
    build_time: str,
    results: list[dict[str, object]],
    partial: bool,
) -> None:
    print("[3/3] 写入校验和与构建信息")
    merged: dict[str, dict[str, object]] = {}
    if partial:
        # 局部构建时保留 dist/ 中同版本且文件仍存在的其他平台记录，避免覆盖完整清单
        for item in load_existing_artifacts(version):
            merged[str(item["target"])] = item
    for item in results:
        merged[str(item["target"])] = item
    ordered = [merged[target[0]] for target in TARGETS if target[0] in merged]

    sums_lines = [f"{item['sha256']}  {item['file']}" for item in ordered]
    (DIST_DIR / "SHA256SUMS").write_text("\n".join(sums_lines) + "\n", encoding="utf-8")

    info = {
        "name": "panlite",
        "version": version,
        "commit": commit,
        "build_time": build_time,
        "artifacts": ordered,
    }
    (DIST_DIR / "BUILD-INFO.json").write_text(
        json.dumps(info, ensure_ascii=False, indent=2) + "\n", encoding="utf-8"
    )


def print_summary(version: str, commit: str, build_time: str, results: list[dict[str, object]]) -> None:
    print("")
    print(f"构建完成：PanLite v{version}（commit {commit}，built {build_time}）")
    print(f"输出目录：{DIST_DIR}")
    for item in results:
        size_mb = int(item["size"]) / (1024 * 1024)
        print(f"  - {item['file']}  ({size_mb:.1f} MB)  sha256={str(item['sha256'])[:16]}…")
    print("  - SHA256SUMS / BUILD-INFO.json")
    print("")
    print("提示：运行可执行文件加 `-version` 可查看内嵌版本号（如 panlite-vX.Y.Z-windows-x64.exe -version）。")


def select_targets(raw_values: list[str] | None) -> list[tuple[str, str, str, str]]:
    if not raw_values:
        return list(TARGETS)
    valid = {target[0]: target for target in TARGETS}
    names: list[str] = []
    for raw in raw_values:
        for token in raw.replace("，", ",").split(","):
            name = token.strip().lower()
            if not name:
                continue
            if name == "all":
                return list(TARGETS)
            if name not in valid:
                choices = "、".join(valid)
                raise SystemExit(f"错误：未知目标平台 {name!r}，可选值：{choices}（或 all）。")
            if name not in names:
                names.append(name)
    if not names:
        raise SystemExit("错误：--target 不能为空。")
    return [valid[name] for name in names]


def parse_args(argv: list[str]) -> argparse.Namespace:
    parser = argparse.ArgumentParser(
        prog="build.py",
        description="构建 PanLite 单二进制（Windows x64 / Linux x64 / Linux ARM64，内嵌前端与版本号）",
    )
    parser.add_argument(
        "--version",
        help="指定版本号（默认读取 web/package.json 的 version；可带或不带前缀 v）",
    )
    parser.add_argument(
        "-t",
        "--target",
        action="append",
        metavar="TARGET",
        help=(
            "仅构建指定平台，可重复或逗号分隔："
            "windows-x64、linux-x64、linux-arm64（默认全部；all 表示全部）"
        ),
    )
    parser.add_argument(
        "--skip-web",
        action="store_true",
        help="跳过前端构建，直接复用 backend/web/dist 编译 Go 二进制",
    )
    parser.add_argument(
        "--clean",
        action="store_true",
        help="构建前清空 dist/ 目录",
    )
    return parser.parse_args(argv)


def main(argv: list[str]) -> int:
    configure_stdio()
    args = parse_args(argv)
    targets = select_targets(args.target)
    version = normalize_version(args.version if args.version else read_package_version())
    commit = detect_commit()
    build_time = dt.datetime.now(dt.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")

    if args.clean and DIST_DIR.exists():
        print(f"清理输出目录：{DIST_DIR}")
        shutil.rmtree(DIST_DIR)

    if args.skip_web:
        print("[1/3] 跳过前端构建（--skip-web）")
    else:
        build_frontend()
    ensure_frontend_dist()

    results = build_binary(version, commit, build_time, targets)
    partial = len(targets) != len(TARGETS)
    write_metadata(version, commit, build_time, results, partial)
    print_summary(version, commit, build_time, results)
    return 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv[1:]))