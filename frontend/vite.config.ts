import react from '@vitejs/plugin-react'
import { defineConfig } from 'vite'

// 개발 중에는 /api 요청을 로컬 Go 서버로 넘긴다. 배포 때는 Go 서버가 빌드된 화면을 함께 내보낸다.
export default defineConfig({
  plugins: [react()],
  server: { proxy: { '/api': 'http://127.0.0.1:8080' } },
})
