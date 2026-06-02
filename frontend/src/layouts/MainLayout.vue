<template>
  <el-container class="app-shell">
    <el-header class="topbar fixed-topbar">
      <div class="brand-wrap">
        <img class="brand-icon-img" src="/app-icon.svg" alt="app-icon" />
        <div class="brand">政府科研项目查重与归档平台</div>
      </div>
      <el-dropdown>
        <div class="user user-menu">
          <el-badge v-if="isAdmin" :value="pendingCount" :hidden="pendingCount === 0" class="notice-badge">
            <el-button circle size="small" @click.stop="toggleNotice">
              <el-icon><Bell /></el-icon>
            </el-button>
          </el-badge>
          <el-avatar :size="28">{{ displayName.slice(0, 1) }}</el-avatar>
          <span>{{ displayName }}</span>
        </div>
        <template #dropdown>
          <el-dropdown-menu>
            <el-dropdown-item @click="showPwdDialog = true">修改密码</el-dropdown-item>
            <el-dropdown-item @click="logout">退出登录</el-dropdown-item>
          </el-dropdown-menu>
        </template>
      </el-dropdown>
    </el-header>
    <el-container class="layout-body">
      <el-aside :width="isCollapsed ? '72px' : '216px'" class="aside fixed-aside" :class="{ collapsed: isCollapsed }">
        <el-menu :default-active="$route.path" router class="menu" :collapse="isCollapsed">
          <div class="menu-group" v-if="!isCollapsed">业务功能</div>
          <el-tooltip content="主页" placement="right" :disabled="!isCollapsed">
            <el-menu-item index="/app/dashboard">
              <el-icon class="menu-icon-wrap"><House /></el-icon>
              <span>主页</span>
            </el-menu-item>
          </el-tooltip>
          <div class="menu-group" v-if="!isCollapsed">任务中心</div>
          <el-tooltip content="查重" placement="right" :disabled="!isCollapsed">
            <el-menu-item index="/app/duplicate">
              <el-icon class="menu-icon-wrap"><Search /></el-icon>
              <span>查重</span>
            </el-menu-item>
          </el-tooltip>
          <el-tooltip content="归档" placement="right" :disabled="!isCollapsed">
            <el-menu-item index="/app/archive">
              <el-icon class="menu-icon-wrap"><FolderOpened /></el-icon>
              <span>归档</span>
            </el-menu-item>
          </el-tooltip>
        </el-menu>
        <div class="aside-toggle aside-toggle-bottom">
          <el-button circle size="small" @click="isCollapsed = !isCollapsed">
            <el-icon><Fold v-if="!isCollapsed" /><Expand v-else /></el-icon>
          </el-button>
        </div>
      </el-aside>
      <el-main class="main scroll-main" :class="{ 'main-collapsed': isCollapsed }"><router-view /></el-main>
    </el-container>

    <el-dialog v-model="showPwdDialog" title="修改密码" width="420px">
      <el-form>
        <el-form-item label="原密码" label-width="80px"><el-input v-model="pwdForm.old_password" show-password /></el-form-item>
        <el-form-item label="新密码" label-width="80px"><el-input v-model="pwdForm.new_password" show-password /></el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="showPwdDialog = false">取消</el-button>
        <el-button type="primary" :loading="pwdLoading" @click="submitPasswordChange">保存</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="showNoticeDialog" title="阶段修改申请通知" width="760px">
      <el-table :data="pendingRequests" size="small" border>
        <el-table-column prop="project_id" label="项目ID" min-width="180" />
        <el-table-column prop="stage_code" label="阶段" width="80" />
        <el-table-column prop="requester_user_id" label="申请人" width="120" />
        <el-table-column prop="reason" label="申请原因" min-width="220" />
      </el-table>
      <div class="align-right mt12">
        <el-button @click="goArchive">前往归档页处理</el-button>
      </div>
    </el-dialog>
  </el-container>
</template>

<script setup>
import { Bell, Expand, Fold, FolderOpened, House, Search } from "@element-plus/icons-vue";
import { computed, onMounted, onUnmounted, ref } from "vue";
import { useRouter } from "vue-router";
import { ElMessage } from "element-plus";
import { changePassword } from "../api/auth";
import { listAdminStageUnlockRequests } from "../api/projects";
import { getCurrentUser } from "../api/client";

const currentUser = ref(getCurrentUser());
const displayName = ref(localStorage.getItem("x-display-name") || currentUser.value);
const roleCode = ref(localStorage.getItem("x-role-code") || "user");
const isAdmin = computed(() => roleCode.value === "admin");
const isCollapsed = ref(false);
const showPwdDialog = ref(false);
const pwdLoading = ref(false);
const pwdForm = ref({ old_password: "", new_password: "" });
const showNoticeDialog = ref(false);
const pendingRequests = ref([]);
const pollTimer = ref(null);
const pendingCount = computed(() => pendingRequests.value.length);
const router = useRouter();

function logout() {
  localStorage.removeItem("x-user");
  localStorage.removeItem("x-display-name");
  localStorage.removeItem("x-role-name");
  router.push("/login");
}

async function submitPasswordChange() {
  pwdLoading.value = true;
  try {
    await changePassword(pwdForm.value);
    ElMessage.success("密码修改成功，请重新登录。");
    showPwdDialog.value = false;
    logout();
  } catch (error) {
    ElMessage.error(error.message);
  } finally {
    pwdLoading.value = false;
  }
}

async function refreshNotifications() {
  if (!isAdmin.value) return;
  try {
    const rows = await listAdminStageUnlockRequests();
    pendingRequests.value = rows.filter((r) => r.status === "pending");
  } catch {
    // ignore notification polling errors
  }
}

function toggleNotice() {
  showNoticeDialog.value = true;
}

function goArchive() {
  showNoticeDialog.value = false;
  router.push("/app/archive");
}

onMounted(async () => {
  await refreshNotifications();
  if (isAdmin.value) {
    pollTimer.value = setInterval(refreshNotifications, 5000);
  }
});

onUnmounted(() => {
  if (pollTimer.value) clearInterval(pollTimer.value);
});
</script>
