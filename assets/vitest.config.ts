import { defineConfig } from 'vitest/config'
import preact from '@preact/preset-vite'
import { resolve } from 'path'

export default defineConfig({
  plugins: [preact()],
  test: {
    globals: true,
    environment: 'jsdom',
    setupFiles: './src/test/setup.ts',
    exclude: [
      '**/node_modules/**',
      '**/dist/**',
      '**/.{idea,git,cache,output,temp}/**',
      '**/visual/**',
    ],
    coverage: {
      provider: 'v8',
      reporter: ['text', 'json', 'html'],
      exclude: [
        'node_modules/',
        'src/test/',
        '**/*.test.{ts,tsx}',
        '**/*.config.{ts,js}',
      ],
    },
  },
  resolve: {
    alias: {
      'react': 'preact/compat',
      'react-dom': 'preact/compat',
      'react/jsx-runtime': 'preact/jsx-runtime',
      // Wails 绑定是构建期生成物，且内部 import "/wails/runtime.js"（Vite 桩
      // 插件只挂在 vite.config.ts）。vitest 下 alias 到手写桩，形状一致。
      '../bindings/little-timer/internal/app/backupservice.ts': resolve(
        __dirname,
        'src/test/stubs/wails-bindings.ts',
      ),
      '../bindings/little-timer/internal/app/timerservice.ts': resolve(
        __dirname,
        'src/test/stubs/wails-bindings.ts',
      ),
      '../bindings/little-timer/internal/app/settingsservice.ts': resolve(
        __dirname,
        'src/test/stubs/wails-bindings.ts',
      ),
      '../bindings/little-timer/internal/app/habitservice.ts': resolve(
        __dirname,
        'src/test/stubs/wails-bindings.ts',
      ),
    },
  },
})
