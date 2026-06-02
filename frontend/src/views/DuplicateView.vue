<script setup>
import { DataAnalysis, Files } from "@element-plus/icons-vue";
import { computed, onMounted, onUnmounted, ref } from "vue";
import { ElMessage } from "element-plus";
import { createDuplicateTask, downloadReport, fetchReportText, listDuplicateTasks } from "../api/duplicateTasks";

const loading = ref(false);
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

async function loadTasks() {
  loading.value = true;
  try {
    tasks.value = await listDuplicateTasks();
  } catch (error) {
    ElMessage.error(error.message);
  } finally {
    loading.value = false;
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

onMounted(async () => {
  await loadTasks();
  pollTimer.value = setInterval(loadTasks, 3000);
});

onUnmounted(() => {
  if (pollTimer.value) clearInterval(pollTimer.value);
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
            <el-progress :percentage="task.progress" :stroke-width="10" />
            <div class="task-time">更新时间 {{ formatTime(task.updated_at) }}</div>
          </div>
          <div class="task-right">
            <el-button v-if="task.status === '完成'" size="small" @click="handlePreview(task.id)">查看报告</el-button>
            <el-button v-if="task.status === '完成'" size="small" type="primary" plain @click="handleDownload(task.id)">下载PDF</el-button>
            <span v-else-if="task.status === '失败'" class="task-processing">任务失败：{{ task.error_message || "请重试" }}</span>
            <span v-else class="task-processing">自动刷新中...</span>
          </div>
        </div>
      </div>
    </el-card>

    <el-dialog v-model="previewVisible" title="查重报告预览" width="80%">
      <iframe :srcdoc="previewHtml" class="report-frame" />
    </el-dialog>
  </div>
</template>
