<script setup>
import { Download, Files, Search } from "@element-plus/icons-vue";
import { computed, onMounted, ref } from "vue";
import { ElMessage } from "element-plus";
import { downloadProjectFile, getProject, listProjectStages, listProjects } from "../api/projects";

const loading = ref(false);
const rows = ref([]);
const filters = ref({ name: "", code: "", type: "" });
const detailVisible = ref(false);
const detailLoading = ref(false);
const currentProject = ref(null);
const activeStageTab = ref("01");
const stageProgressMap = ref({});
const STAGE_CODES = ["01", "02", "03", "04", "05"];
const STAGE_LABELS = { "01": "申报", "02": "立项", "03": "实施", "04": "验收", "05": "后续" };

const filteredRows = computed(() =>
  rows.value.filter(
    (r) =>
      r.project_name.includes(filters.value.name) &&
      r.project_code.includes(filters.value.code) &&
      r.project_type.includes(filters.value.type)
  )
);

const stats = computed(() => [
  { label: "项目总数", value: rows.value.length, trend: "-", tone: "info" },
  { label: "归档项目总数", value: rows.value.filter((r) => r.archive_status === "archived").length, trend: "-", tone: "success" },
  { label: "活跃项目数", value: rows.value.filter((r) => r.project_status === "active").length, trend: "-", tone: "primary" },
  { label: "待补充项目", value: rows.value.filter((r) => stageProgressMap.value[r.id] < 5).length, trend: "-", tone: "warning" }
]);

async function loadProjects() {
  loading.value = true;
  try {
    rows.value = await listProjects();
    const progressEntries = await Promise.all(
      rows.value.map(async (p) => {
        try {
          const stages = await listProjectStages(p.id);
          return [p.id, stages.filter((s) => s.status === "archived").length];
        } catch {
          return [p.id, 0];
        }
      })
    );
    stageProgressMap.value = Object.fromEntries(progressEntries);
  } catch (error) {
    ElMessage.error(error.message);
  } finally {
    loading.value = false;
  }
}

async function openDetail(projectId) {
  detailVisible.value = true;
  detailLoading.value = true;
  activeStageTab.value = "01";
  try {
    currentProject.value = await getProject(projectId);
    const firstNonEmpty = STAGE_CODES.find((code) => (filesByStage.value[code] || []).length > 0);
    if (firstNonEmpty) activeStageTab.value = firstNonEmpty;
  } catch (error) {
    ElMessage.error(error.message);
  } finally {
    detailLoading.value = false;
  }
}

async function handleDownload(projectId, fileId, filename) {
  try {
    await downloadProjectFile(projectId, fileId, filename);
  } catch (error) {
    ElMessage.error(error.message);
  }
}

function inferStageCode(kind) {
  const text = String(kind || "");
  const prefixed = text.match(/^(\d{2}):/);
  if (prefixed) return prefixed[1];
  if (text.includes("申报")) return "01";
  if (text.includes("立项") || text.includes("任务书") || text.includes("合同")) return "02";
  if (text.includes("实施") || text.includes("变更") || text.includes("年度") || text.includes("经费")) return "03";
  if (text.includes("验收") || text.includes("审计") || text.includes("决算")) return "04";
  if (text.includes("后续") || text.includes("回头看") || text.includes("后评价")) return "05";
  return "03";
}

function pureKind(kind) {
  const text = String(kind || "");
  const idx = text.indexOf(":");
  if (idx > 0 && /^\d{2}$/.test(text.slice(0, idx))) {
    return text.slice(idx + 1);
  }
  return text;
}

const filesByStage = computed(() => {
  const grouped = { "01": [], "02": [], "03": [], "04": [], "05": [] };
  const files = currentProject.value?.files || [];
  for (const file of files) {
    grouped[inferStageCode(file.kind)].push(file);
  }
  return grouped;
});

onMounted(loadProjects);
</script>

<template>
  <div class="page">
    <el-row :gutter="16">
      <el-col v-for="item in stats" :key="item.label" :span="6">
        <el-card :class="`stat-card stat-${item.tone}`">
          <div class="stat-title">{{ item.label }}</div>
          <div class="stat-value">{{ item.value }}</div>
          <div class="stat-trend">较上月 {{ item.trend }}</div>
        </el-card>
      </el-col>
    </el-row>

    <el-card class="mt16">
      <template #header>
        <div class="card-header">
          <span class="header-title"><el-icon><Files /></el-icon>项目检索与文件下载</span>
          <el-button type="primary" plain @click="loadProjects"><el-icon><Search /></el-icon>刷新</el-button>
        </div>
      </template>
      <el-form inline class="toolbar-form">
        <el-form-item label="项目名称"><el-input v-model="filters.name" placeholder="请输入项目名称" /></el-form-item>
        <el-form-item label="项目编号"><el-input v-model="filters.code" placeholder="请输入项目编号" /></el-form-item>
        <el-form-item label="项目类型"><el-input v-model="filters.type" placeholder="请输入项目类型" /></el-form-item>
      </el-form>
      <el-table :data="filteredRows" border v-loading="loading">
        <el-table-column prop="project_code" label="项目编号" />
        <el-table-column prop="project_name" label="项目名称" />
        <el-table-column prop="project_type" label="项目类型" />
        <el-table-column prop="owner_name" label="负责人" />
        <el-table-column prop="updated_at" label="更新时间" />
        <el-table-column label="阶段进度">
          <template #default="{ row }">
            <el-tag :type="(stageProgressMap[row.id] || 0) === 5 ? 'success' : 'warning'" effect="light">{{ stageProgressMap[row.id] || 0 }}/5</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="操作" width="120">
          <template #default="{ row }">
            <el-link type="primary" @click="openDetail(row.id)">详情</el-link>
          </template>
        </el-table-column>
      </el-table>
    </el-card>

    <el-dialog v-model="detailVisible" title="项目详情与文件下载" width="980px">
      <div v-loading="detailLoading" v-if="currentProject">
        <el-descriptions :column="3" border size="small">
          <el-descriptions-item label="项目名称">{{ currentProject.project_name }}</el-descriptions-item>
          <el-descriptions-item label="项目编号">{{ currentProject.project_code }}</el-descriptions-item>
          <el-descriptions-item label="项目类型">{{ currentProject.project_type }}</el-descriptions-item>
          <el-descriptions-item label="负责人">{{ currentProject.owner_name }}</el-descriptions-item>
          <el-descriptions-item label="事业部">{{ currentProject.division }}</el-descriptions-item>
          <el-descriptions-item label="部门">{{ currentProject.department }}</el-descriptions-item>
        </el-descriptions>
        <el-tabs v-model="activeStageTab" class="mt16">
          <el-tab-pane v-for="code in STAGE_CODES" :key="code" :name="code" :label="`${code}-${STAGE_LABELS[code]}`">
            <el-table :data="filesByStage[code]" border>
              <el-table-column label="材料类型">
                <template #default="{ row }">{{ pureKind(row.kind) }}</template>
              </el-table-column>
              <el-table-column prop="filename" label="文件名" />
              <el-table-column prop="version" label="版本" width="70" />
              <el-table-column prop="parse_status" label="解析状态" width="100" />
              <el-table-column label="操作" width="120">
                <template #default="{ row }">
                  <el-button size="small" type="primary" plain @click="handleDownload(currentProject.id, row.id, row.filename)">
                    <el-icon><Download /></el-icon>下载
                  </el-button>
                </template>
              </el-table-column>
            </el-table>
          </el-tab-pane>
        </el-tabs>
      </div>
    </el-dialog>
  </div>
</template>
