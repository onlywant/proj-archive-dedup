import { createRouter, createWebHashHistory } from "vue-router";
import LoginView from "../views/LoginView.vue";
import MainLayout from "../layouts/MainLayout.vue";
import DashboardView from "../views/DashboardView.vue";
import DuplicateView from "../views/DuplicateView.vue";
import ArchiveView from "../views/ArchiveView.vue";

const routes = [
  { path: "/", redirect: "/login" },
  { path: "/login", component: LoginView },
  {
    path: "/app",
    component: MainLayout,
    redirect: "/app/dashboard",
    children: [
      { path: "dashboard", component: DashboardView },
      { path: "duplicate", component: DuplicateView },
      { path: "archive", component: ArchiveView }
    ]
  }
];

const router = createRouter({
  history: createWebHashHistory(),
  routes
});

export default router;
