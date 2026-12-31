import { defineConfig, loadEnv } from 'vite'
import vue from '@vitejs/plugin-vue'

export default defineConfig(({ command, mode }) => {
  const plugins = [vue()]
  if (command !== 'serve')
    return {
      plugins,
      build: {
        rolldownOptions: {
          output: {
            codeSplitting: {
              groups: [
                { name: 'framework', test: /node_modules\/(?:@vue|vue|vue-router|@lucide)\// },
                { name: 'messages', test: /src\/\w+Messages\.ts$/ },
              ],
            },
          },
        },
      },
    }

  // Keep the upstream address in the dev server, never in the browser bundle.
  const { DEVOPS_API_PROXY = 'http://127.0.0.1:18180' } = loadEnv(mode, process.cwd(), 'DEVOPS_')
  const url = new URL(DEVOPS_API_PROXY)
  if (
    !['http:', 'https:'].includes(url.protocol) ||
    url.username ||
    url.password ||
    url.pathname !== '/' ||
    url.search ||
    url.hash
  ) {
    throw new Error('DEVOPS_API_PROXY 必须是 HTTP(S) 服务地址，不含凭据、路径或查询参数。')
  }
  return {
    plugins,
    // Avoid a dev-server reload on the first kubeconfig import or encryption.
    optimizeDeps: { include: ['yaml', 'jose'] },
    server: {
      proxy: { '^/(?:openapi|api)(?:/|$)': { target: url.origin, changeOrigin: true } },
    },
  }
})
