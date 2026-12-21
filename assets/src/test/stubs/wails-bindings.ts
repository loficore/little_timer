/**
 * Wails 绑定桩 —— 只给 vitest 用。
 *
 * 真绑定（`assets/src/bindings/**`）是构建期生成物（.gitignore 里），而且
 * 内部 `import ... from "/wails/runtime.js"` 在 vitest 里无法解析（Vite 的
 * `/wails/runtime.js` 桩插件只挂在 vite.config.ts，没挂 vitest.config.ts）。
 * 于是 vitest.config.ts 把四个绑定模块 alias 到本文件：被测代码的动态
 * import 拿到的是一个形状相同的模块，测试就能断言"调用了哪个绑定方法"。
 *
 * 桩方法默认抛错（说明该路径没被测试覆盖），只有被断言的绑定被实现成
 * vi.fn()，测试可读调用参数。
 */

import { vi } from "vitest";

/** 凭据重置：安卓侧的重置出口（Wails 绑定）。 */
export const ResetCredentials = vi.fn(async () => ({ success: true }));

/** 其余绑定方法未被本套件覆盖 —— 调用即视为测试写错了。 */
const notStubbed = (name: string) => async () => {
  throw new Error(`Wails 绑定桩：${name} 未打桩`);
};

export const CreateBackup = notStubbed("CreateBackup");
export const CredentialStatus = notStubbed("CredentialStatus");
export const DeleteBackup = notStubbed("DeleteBackup");
export const GetBackupConfig = notStubbed("GetBackupConfig");
export const UpdateBackupConfig = notStubbed("UpdateBackupConfig");
export const VerifyBackup = notStubbed("VerifyBackup");
export const GetState = notStubbed("GetState");
export const StartTimer = notStubbed("StartTimer");
export const GetBasicConfig = notStubbed("GetBasicConfig");
export const UpdateBasicConfig = notStubbed("UpdateBasicConfig");
export const ListSets = notStubbed("ListSets");
