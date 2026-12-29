import { createApp } from 'vue'
import { createRouter, createWebHistory } from 'vue-router'
import App from './App.vue'
import Projects from './Projects.vue'
import Builds from './Builds.vue'
import Members from './Members.vue'
import './style.css'

const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: '/projects', component: Projects },
    { path: '/projects/:id', redirect: (to) => to.path + '/runs' },
    { path: '/projects/:id/runs', component: Builds },
    { path: '/projects/:id/members', component: Members },
    { path: '/:pathMatch(.*)*', redirect: '/projects' },
  ],
  scrollBehavior: () => ({ top: 0 }),
})

createApp(App).use(router).mount('#app')
