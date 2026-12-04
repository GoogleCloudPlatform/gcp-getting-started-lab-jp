import { defineConfig } from 'vitest/config'

// styles.test.ts reads styles.css as text; vitest blanks CSS imports unless they are included here.
export default defineConfig({ test: { css: { include: [/styles\.css/] } } })
