<script setup>
import { DataAnalysis, Files } from "@element-plus/icons-vue";
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import { ElMessage } from "element-plus";
import { createDuplicateTask, downloadReport, fetchReportText, listDuplicateTasks } from "../api/duplicateTasks";

const loading = ref(true);
const submitting = ref(false);
const tasks = ref([]);
const pollTimer = ref(null);
const file = ref(null);
const previewVisible = ref(false);
const previewHtml = ref("");
const uploadRef = ref(null);
const activeStatus = ref("all");

const statusMeta = {
  待处理: { type: "info", text: "待处理" },
  解析中: { type: "warning", text: "解析中" },
  查重中: { type: "warning", text: "查重中" },
  生成报告中: { type: "warning", text: "生成报告中" },
  完成: { type: "success", text: "完成" },
  失败: { type: "danger", text: "失败" }
};

const statusStats = computed(() => {
  const processing = tasks.value.filter((t) => t.status !== "完成" && t.status !== "失败").length;
  const success = tasks.value.filter((t) => t.status === "完成").length;
  const failed = tasks.value.filter((t) => t.status === "失败").length;
  return { processing, success, failed };
});

const visibleTasks = computed(() => {
  if (activeStatus.value === "processing") return tasks.value.filter((t) => t.status !== "完成" && t.status !== "失败");
  if (activeStatus.value === "success") return tasks.value.filter((t) => t.status === "完成");
  if (activeStatus.value === "failed") return tasks.value.filter((t) => t.status === "失败");
  return tasks.value;
});

const hasProcessingTasks = computed(() => tasks.value.some((t) => t.status !== "完成" && t.status !== "失败"));

async function loadTasks(options = {}) {
  const { silent = false } = options;
  if (!silent) {
    loading.value = true;
  }
  try {
    tasks.value = await listDuplicateTasks();
  } catch (error) {
    if (!silent) {
      ElMessage.error(error.message);
    }
  } finally {
    if (!silent) {
      loading.value = false;
    }
  }
}

function onFileChange(uploadFile) {
  file.value = uploadFile.raw;
}

function removeFile() {
  file.value = null;
  uploadRef.value?.clearFiles();
}

async function submitTask() {
  if (!file.value) {
    ElMessage.warning("请先上传任务书文件。");
    return;
  }
  submitting.value = true;
  try {
    await createDuplicateTask(file.value);
    ElMessage.success("查重任务已创建。");
    removeFile();
    await loadTasks();
  } catch (error) {
    ElMessage.error(error.message);
  } finally {
    submitting.value = false;
  }
}

async function handlePreview(taskId) {
  try {
    previewHtml.value = await fetchReportText(taskId);
    previewVisible.value = true;
  } catch (error) {
    ElMessage.error(error.message);
  }
}

async function handleDownload(taskId) {
  try {
    await downloadReport(taskId, "pdf");
  } catch (error) {
    ElMessage.error(error.message);
  }
}

function formatTime(value) {
  if (!value) return "-";
  return String(value).replace("T", " ").slice(0, 19);
}

function errorText(task) {
  return String(task?.error_message || "请重新提交任务。")
    .replace(/^查重任务执行失败:\s*/u, "")
    .trim();
}

function progressStatus(task) {
  if (task.status === "失败") return "exception";
  if (task.status === "完成") return "success";
  return "";
}

function startPolling() {
  if (pollTimer.value) return;
  pollTimer.value = setInterval(() => {
    void loadTasks({ silent: true });
  }, 3000);
}

function stopPolling() {
  if (!pollTimer.value) return;
  clearInterval(pollTimer.value);
  pollTimer.value = null;
}

onMounted(async () => {
  await loadTasks();
  if (hasProcessingTasks.value) {
    startPolling();
  }
});

onUnmounted(() => {
  stopPolling();
});

watch(hasProcessingTasks, (value) => {
  if (value) {
    startPolling();
    return;
  }
  stopPolling();
});
</script>

<template>
  <div class="page">
    <el-card class="guide-card compact-task-card">
      <template #header>
        <div class="card-header">
          <span class="header-title"><el-icon><DataAnalysis /></el-icon>新建查重任务</span>
        </div>
      </template>
      <div class="task-toolbar" :class="{ ready: !!file }">
        <el-upload ref="uploadRef" :auto-upload="false" :limit="1" accept=".pdf,.doc,.docx" :on-change="onFileChange" :show-file-list="false">
          <el-button>
            <el-icon><Files /></el-icon>
            选择文件
          </el-button>
        </el-upload>
        <div class="file-pill" :class="{ empty: !file }">
          <span>{{ file?.name || "未选择文件" }}</span>
          <el-button v-if="file" link type="danger" @click="removeFile">移除</el-button>
        </div>
        <el-button type="primary" :loading="submitting" :disabled="!file" @click="submitTask">开始查重</el-button>
      </div>
      <div class="file-tip">支持 pdf / doc / docx</div>
    </el-card>

    <el-card class="mt16">
      <template #header>
        <div class="card-header">
          <span class="header-title"><el-icon><DataAnalysis /></el-icon>查重任务历史</span>
          <el-button size="small" @click="loadTasks">刷新</el-button>
        </div>
      </template>
      <div class="task-stats">
        <button class="stat-pill" :class="{ active: activeStatus === 'all' }" @click="activeStatus = 'all'">全部 {{ tasks.length }}</button>
        <button class="stat-pill warning" :class="{ active: activeStatus === 'processing' }" @click="activeStatus = 'processing'">处理中 {{ statusStats.processing }}</button>
        <button class="stat-pill success" :class="{ active: activeStatus === 'success' }" @click="activeStatus = 'success'">完成 {{ statusStats.success }}</button>
        <button class="stat-pill danger" :class="{ active: activeStatus === 'failed' }" @click="activeStatus = 'failed'">失败 {{ statusStats.failed }}</button>
      </div>
      <div v-loading="loading">
        <div v-if="!visibleTasks.length" class="empty-tip">暂无查重任务</div>
        <div v-for="task in visibleTasks" :key="task.id" class="task-card">
          <div class="task-left">
            <div class="task-file">{{ task.source_filename }}</div>
            <div class="task-id">{{ task.id }}</div>
            <div class="task-time">创建时间 {{ formatTime(task.created_at) }}</div>
          </div>
          <div class="task-center">
            <el-tag :type="statusMeta[task.status]?.type || 'info'" effect="light">{{ statusMeta[task.status]?.text || task.status }}</el-tag>
            <el-progress class="task-progress" :percentage="task.progress" :stroke-width="10" :status="progressStatus(task)" />
            <div class="task-time">更新时间 {{ formatTime(task.updated_at) }}</div>
            <div v-if="task.status === '失败'" class="task-error">{{ errorText(task) }}</div>
          </div>
          <div class="task-right">
            <template v-if="task.status === '完成'">
              <el-button size="small" class="task-action-button" @click="handlePreview(task.id)">查看报告</el-button>
              <el-button size="small" class="task-action-button" type="primary" plain @click="handleDownload(task.id)">下载PDF</el-button>
            </template>
            <template v-else-if="task.status === '失败'">
              <el-button size="small" class="task-action-button" @click="loadTasks">刷新状态</el-button>
              <div class="task-action-placeholder" aria-hidden="true"></div>
            </template>
            <template v-else>
              <span class="task-processing">自动刷新中...</span>
              <div class="task-action-placeholder" aria-hidden="true"></div>
            </template>
          </div>
        </div>
      </div>
    </el-card>

    <el-dialog v-model="previewVisible" title="查重报告预览" width="80%">
      <iframe :srcdoc="previewHtml" class="report-frame" />
    </el-dialog>
  </div>
</template>

<style scoped>
.task-card {
  display: grid;
  grid-template-columns: minmax(220px, 1.2fr) minmax(280px, 1.8fr) 208px;
  gap: 16px;
  align-items: center;
}

.task-left,
.task-center,
.task-right {
  min-width: 0;
}

.task-file,
.task-id,
.task-time,
.task-processing,
.task-error {
  overflow-wrap: anywhere;
  word-break: break-word;
}

.task-file {
  font-weight: 600;
}

.task-center {
  display: flex;
  flex-direction: column;
  gap: 8px;
  min-width: 0;
}

.task-progress {
  width: 100%;
}

.task-right {
  display: flex;
  flex-direction: column;
  align-items: stretch;
  justify-content: center;
  gap: 8px;
  width: 208px;
}

.task-action-button {
  width: 100%;
  margin-left: 0;
}

:deep(.task-action-button > span) {
  display: inline-flex;
  justify-content: center;
  width: 100%;
}

.task-action-placeholder {
  width: 100%;
  height: 24px;
}

.task-processing {
  font-size: 12px;
  color: #7e93aa;
}

.task-error {
  color: var(--el-color-danger);
  font-size: 12px;
  line-height: 1.6;
  padding: 8px 10px;
  border-radius: 8px;
  background: var(--el-color-danger-light-9);
  border: 1px solid var(--el-color-danger-light-5);
}

@media (max-width: 960px) {
  .task-card {
    grid-template-columns: 1fr;
    align-items: stretch;
  }

  .task-right {
    width: 100%;
  }
}
</style>
