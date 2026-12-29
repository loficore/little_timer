/**
 * PlanPage —— 「计划」页：调度计划面板容器。
 *
 * 顶栏只放页名(R5)，面板内容直接渲染 SchedulePage，不再各自渲染 h1。
 */
import { SchedulePage } from "./SchedulePage";
import { t } from "./utils/i18n";

/** 计划页：仅渲染调度面板 SchedulePage。 */
export function PlanPage() {
  return (
    <div className="flex flex-col flex-1 bg-transparent overflow-hidden">
      <header className="navbar my-topbar shrink-0 px-2 sm:px-3">
        <div className="flex-1 flex justify-center">
          <span className="my-topbar-title text-xl font-bold">{t("plan.title")}</span>
        </div>
      </header>

      <div className="flex-1 overflow-y-auto px-4 sm:px-6 py-4">
        <div className="container mx-auto max-w-6xl">
          <SchedulePage />
        </div>
      </div>
    </div>
  );
}
