<script setup>
import { nextTick, onMounted, ref, watch } from "vue";
import { ElMessage } from "element-plus";
import { bootstrapAdmin, getBootstrapStatus, login, registerUser } from "../api/auth";

const activeTab = ref("login");
const loading = ref(false);
const needsBootstrap = ref(false);
const loginForm = ref({ username: "", password: "" });
const registerForm = ref({ username: "", display_name: "", password: "" });
const bootstrapForm = ref({ username: "admin", display_name: "系统管理员", password: "" });
const loginUsernameRef = ref(null);

function focusLoginUsername() {
  nextTick(() => {
    loginUsernameRef.value?.focus?.();
  });
}

async function submitLogin(router) {
  loading.value = true;
  try {
    const result = await login(loginForm.value);
    localStorage.setItem("x-user", result.user.username);
    localStorage.setItem("x-display-name", result.user.display_name);
    localStorage.setItem("x-role-code", result.user.role_code);
    localStorage.setItem("x-role-name", result.user.role_name);
    router.push("/app/dashboard");
  } catch (error) {
    ElMessage.error(error.message);
  } finally {
    loading.value = false;
  }
}

async function submitRegister() {
  loading.value = true;
  try {
    await registerUser(registerForm.value);
    ElMessage.success("注册成功，请登录。");
    activeTab.value = "login";
    loginForm.value.username = registerForm.value.username;
    registerForm.value = { username: "", display_name: "", password: "" };
  } catch (error) {
    ElMessage.error(error.message);
  } finally {
    loading.value = false;
  }
}

async function loadBootstrapStatus() {
  try {
    const result = await getBootstrapStatus();
    needsBootstrap.value = result.needs_admin_init;
    bootstrapForm.value.username = result.admin_username;
  } catch (error) {
    ElMessage.error(error.message);
  }
}

async function submitBootstrap() {
  loading.value = true;
  try {
    const result = await bootstrapAdmin(bootstrapForm.value);
    needsBootstrap.value = false;
    loginForm.value.username = result.username;
    ElMessage.success("管理员初始化完成，请登录。");
  } catch (error) {
    ElMessage.error(error.message);
  } finally {
    loading.value = false;
  }
}

onMounted(async () => {
  await loadBootstrapStatus();
  if (!needsBootstrap.value) {
    focusLoginUsername();
  }
});

watch(activeTab, (tab) => {
  if (tab === "login" && !needsBootstrap.value) {
    focusLoginUsername();
  }
});
</script>

<template>
  <div class="login-wrap">
    <div class="login-layout">
      <aside class="login-hero">
        <div class="login-hero-content">
          <img class="login-hero-logo" src="/app-icon.svg" alt="app-icon" />
          <h2>政府科研项目查重与归档平台</h2>
          <p>离线私有化部署 · 全流程可审计 · 阶段化归档管理</p>
        </div>
        <img class="login-hero-illustration" src="/login-hero.svg" alt="login-hero" />
      </aside>
      <section class="login-panel">
        <div class="login-card">
          <div class="login-brand">
            <img class="login-brand-icon" src="/app-icon.svg" alt="app-icon" />
            <div class="login-brand-text">
              <div class="login-brand-title">用户登录</div>
              <div class="login-brand-subtitle">查重与归档工作台</div>
            </div>
          </div>
          <el-alert v-if="needsBootstrap" type="warning" :closable="false" show-icon title="首次启动：请先初始化管理员账号" />
          <el-form v-if="needsBootstrap" class="mt12">
            <el-form-item label="管理员账号">
              <el-input v-model="bootstrapForm.username" placeholder="管理员用户名" />
            </el-form-item>
            <el-form-item label="显示名称">
              <el-input v-model="bootstrapForm.display_name" placeholder="显示名称" />
            </el-form-item>
            <el-form-item label="初始密码">
              <el-input v-model="bootstrapForm.password" show-password placeholder="至少6位" />
            </el-form-item>
            <el-button type="primary" class="w-full" :loading="loading" @click="submitBootstrap">完成初始化</el-button>
          </el-form>
          <template v-else>
            <el-tabs v-model="activeTab" stretch>
              <el-tab-pane label="登录" name="login" />
              <el-tab-pane label="注册普通用户" name="register" />
            </el-tabs>
            <el-form v-if="activeTab === 'login'">
              <el-form-item>
                <el-input ref="loginUsernameRef" v-model="loginForm.username" placeholder="用户名" @keyup.enter="submitLogin($router)" />
              </el-form-item>
              <el-form-item>
                <el-input v-model="loginForm.password" placeholder="密码" show-password @keyup.enter="submitLogin($router)" />
              </el-form-item>
              <el-button type="primary" class="w-full" :loading="loading" @click="submitLogin($router)">登录</el-button>
            </el-form>
            <el-form v-else>
              <el-form-item>
                <el-input v-model="registerForm.username" placeholder="用户名（3-64位）" />
              </el-form-item>
              <el-form-item>
                <el-input v-model="registerForm.display_name" placeholder="显示名称" />
              </el-form-item>
              <el-form-item>
                <el-input v-model="registerForm.password" placeholder="密码（至少6位）" show-password />
              </el-form-item>
              <el-button type="primary" class="w-full" :loading="loading" @click="submitRegister">注册</el-button>
            </el-form>
          </template>
        </div>
      </section>
    </div>
  </div>
</template>
