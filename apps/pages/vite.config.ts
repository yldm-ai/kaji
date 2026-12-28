import { defineConfig } from "vite-plus";

const ignorePatterns = ["dist/**", ".wrangler/**"];

export default defineConfig({
  fmt: { ignorePatterns, printWidth: 120 },
  lint: { ignorePatterns, options: { typeAware: true, typeCheck: true } },
  // A test with settings of its own starts another workerd.
  test: { include: ["test/**/*.test.ts"], environment: "node", testTimeout: 30_000 },
});
