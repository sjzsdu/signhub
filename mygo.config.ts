import { execSync } from "node:child_process";
import { defineConfig } from "mygo-cli";

// 版本号的唯一来源是 git tag，不再手改这里的字面值。
//
// mygo build 会把下面的 version 注入 mygo.packageVersion，Go 侧
// App.Version() 回落到它，因此发布的二进制报的就是发布 tag。
// 在 tag 上 describe 给出 v0.1.0；tag 之后的提交给出 v0.1.0-3-ge4bdcbd，
// 工作区有未提交改动时再追加 -dirty——开发版因此可追溯。
//
// 兜底：仓库没有 tag、不在 git 仓库里（源码包构建），或 CI 浅克隆拿不到
// tag 时，退回 baselineVersion，构建不应因此中断。
const baselineVersion = "0.1.0";

function versionFromTag(): string {
  let described: string;
  try {
    described = execSync("git describe --tags --dirty", {
      encoding: "utf8",
      stdio: ["ignore", "pipe", "ignore"],
    }).trim();
  } catch {
    return baselineVersion;
  }
  // MyGo 对带前缀的 tag 也是去掉 v 再用的，这里保持同一形式。
  const ver = described.replace(/^v/, "");
  return ver || baselineVersion;
}

export default defineConfig({
  name: "signhub",
  identifier: "com.example.signhub",
  version: versionFromTag(),
  icon: "resources/icon.png",
  // `mygo dev` runs devCommand and loads devUrl; `mygo build` runs
  // buildCommand and embeds frontendDist into the app.
  devUrl: "http://localhost:5173",
  devCommand: "npm run dev:web",
  buildCommand: "npm run build:web",
  frontendDist: "dist",
  bindings: "src/mygo.ts",
  out: "build",
  // Phones: `mygo dev -platform ios` and `-platform android` run the app on a
  // simulator, an emulator or a device (`mygo devices` lists them, and
  // `mygo doctor` tells what is missing). What devices and stores need:
  // ios: { team: "ABCDE12345", infoPlist: { NSCameraUsageDescription: "Scan receipts." } },
  // android: { keystore: "upload.jks", keyAlias: "upload", permissions: ["CAMERA"] },
});
