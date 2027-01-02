import { describe, it, expect } from "vitest";
import postcss from "postcss";
// @ts-expect-error — plain ESM postcss plugin module without TS types
import { androidCompatPlugins } from "../../../postcss.android-compat.mjs";

const run = async (css: string) => {
  const res = await postcss(androidCompatPlugins).process(css, { from: undefined });
  return res.css;
};

describe("postcss.android-compat（Chrome 92 / 老 WebView 兼容）", () => {
  it("展平 @layer，规则保留且不再有 @layer", async () => {
    const out = await run(`@layer base { .a { color: red } } @layer utilities { .b { color: blue } }`);
    expect(out).not.toContain("@layer");
    expect(out).toContain(".a");
    expect(out).toContain(".b");
  });

  it("把 oklch()（含自定义属性与带 alpha 表达式）降级为 rgb/rgba", async () => {
    const out = await run(`:root { --c: oklch(63.7% 0.237 25.331); }
      .b { color: oklch(100% 0 0 / calc(var(--depth) * 6%)); }`);
    expect(out).not.toContain("oklch(");
    expect(out).toMatch(/--c:\s*rgb\(/);
    expect(out).toMatch(/rgba\(255,\s*255,\s*255,\s*calc\(var\(--depth\)\s*\*\s*0\.06\)\)/);
  });

  it("从选择器列表中剔除含 :has() 的分支，保留其余分支", async () => {
    const out = await run(`.x:focus-visible, .y:has(:focus-visible) { color: red }
      :root:has(input:checked), [data-theme=light] { --p: 1 }
      .only:has(:checked) { color: blue }`);
    expect(out).toContain(".x:focus-visible");
    expect(out).not.toContain(".y:has");
    expect(out).toContain("[data-theme=light]");
    expect(out).not.toContain(":root:has");
    expect(out).not.toContain(".only");
  });

  it("把 dvh/svh/lvh 单位降级为 vh", async () => {
    const out = await run(`.m { max-height: min(24rem, 70dvh); height: calc(100dvh - 1.5rem); }`);
    expect(out).not.toMatch(/[dsl]vh/);
    expect(out).toContain("70vh");
    expect(out).toContain("calc(100vh - 1.5rem)");
  });

  it("保留被 @supports 保护的 color-mix（老内核会跳过该块）", async () => {
    const out = await run(
      `.a { color: red }
       @supports (color: color-mix(in lab, red, red)) {
         .a { color: color-mix(in oklab, var(--x), var(--y)); }
       }`,
    );
    expect(out).toContain("color-mix(");
    expect(out).toContain("@supports");
  });

  it("守卫：未保护的 color-mix（变量版无法静态求值）让构建失败", async () => {
    await expect(run(`.a { color: color-mix(in oklab, var(--x), var(--y)); }`)).rejects.toThrow(
      /color-mix\(\) 未被 @supports 保护/,
    );
  });

  it("守卫：oklch 分量无法静态求值时让构建失败", async () => {
    await expect(run(`.a { color: oklch(63.7% 0.237 var(--hue)); }`)).rejects.toThrow(
      /现代色彩函数/,
    );
  });

  it("降级器优先于守卫：:has() 与 dvh 都被就地修掉，不触发守卫", async () => {
    const out = await run(`.a:has(.b), .c { height: 100dvh; }`);
    expect(out).not.toContain(":has(");
    expect(out).toContain("100vh");
  });
});
