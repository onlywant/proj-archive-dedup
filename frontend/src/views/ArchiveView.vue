<script setup>
import { FolderChecked } from "@element-plus/icons-vue";
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import { ElMessage } from "element-plus";
import { archiveProject, listArchiveRules } from "../api/archive";
import {
  adminUnlockStageDirect,
  approveStageUnlockRequest,
  createProject,
  createStageUnlockRequest,
  downloadStageSnapshot,
  getProject,
  listAdminStageUnlockRequests,
  listProjectStages,
  listProjects,
  listStageSnapshots,
  rejectStageUnlockRequest
} from "../api/projects";

const STAGES = [
  { code: "01", name: "申报" },
  { code: "02", name: "立项" },
  { code: "03", name: "实施" },
  { code: "04", name: "验收" },
  { code: "05", name: "后续" }
];

const loading = ref(false);
const submitting = ref(false);
const projects = ref([]);
const rules = ref([]);
const selectedProjectId = ref("");
const currentStageCode = ref("01");
const selectedFiles = ref({});
const uploaderVersion = ref({});
const uploaderFileLists = ref({});
const removedKinds = ref({});
const showCreateDialog = ref(false);
const showArchiveConfirm = ref(false);
const showUnlockDialog = ref(false);
const showSnapshotDialog = ref(false);
const unlockReason = ref("");
const stageState = ref({});
const stageStateCache = ref({});
const adminRequests = ref([]);
const projectFiles = ref([]);
const snapshots = ref([]);
const roleCode = ref(localStorage.getItem("x-role-code") || "user");
const stagePollTimer = ref(null);

const createForm = ref({
  project_name: "",
  project_code: "",
  project_type: "",
  division: "",
  department: "",
  owner_name: "",
  uploader_name: localStorage.getItem("x-user") || "admin",
  uploader_contact: ""
});

const projectFilters = ref({ name: "" });
const isAdmin = computed(() => roleCode.value === "admin");
const filteredProjects = computed(() => projects.value.filter((p) => p.project_name.includes(projectFilters.value.name)));
const selectedProject = computed(() => projects.value.find((p) => p.id === selectedProjectId.value) || null);
const selectedRule = computed(() => rules.value.find((r) => r.project_type === selectedProject.value?.project_type) || null);
const stageRule = computed(() => {
  const stageRules = selectedRule.value?.stage_rules || {};
  return stageRules[currentStageCode.value] || null;
});
const requiredKinds = computed(() => stageRule.value?.required_file_kinds || selectedRule.value?.required_file_kinds || []);
const optionalKinds = computed(() => stageRule.value?.optional_file_kinds || selectedRule.value?.optional_file_kinds || []);
const currentStageStatus = computed(() => stageState.value[currentStageCode.value] || "draft");
const currentStageLocked = computed(() => currentStageStatus.value === "archived");
const existingStageFiles = computed(() => {
  const map = {};
  for (const file of projectFiles.value) {
    if (!file.is_current) continue;
    const text = String(file.kind || "");
    const prefix = `${currentStageCode.value}:`;
    if (!text.startsWith(prefix)) continue;
    const pureKind = text.slice(prefix.length);
    map[pureKind] = file;
  }
  return map;
});

function displayStageFilename(kind) {
  if (selectedFiles.value[kind]) return selectedFiles.value[kind].name;
  if (removedKinds.value[kind]) return "未上传";
  if (existingStageFiles.value[kind]) return existingStageFiles.value[kind].filename;
  return "未上传";
}

function stageLabel(status) {
  if (status === "archived") return "已归档";
  if (status === "submitted") return "待确认";
  return "编辑中";
}

function stageTagType(status) {
  if (status === "archived") return "success";
  if (status === "submitted") return "warning";
  return "info";
}

function uploaderKey(kind) {
  return `${kind}-${uploaderVersion.value[kind] || 0}`;
}

function getUploaderFileList(kind) {
  return uploaderFileLists.value[kind] || [];
}

function resetUploader(kind) {
  uploaderVersion.value = { ...uploaderVersion.value, [kind]: (uploaderVersion.value[kind] || 0) + 1 };
  uploaderFileLists.value = { ...uploaderFileLists.value, [kind]: [] };
}

function resetAllUploaders() {
  const allKinds = [...requiredKinds.value, ...optionalKinds.value];
  allKinds.forEach((kind) => resetUploader(kind));
  removedKinds.value = {};
}

async function loadStageMap(projectId) {
  try {
    const rows = await listProjectStages(projectId);
    const mapped = {};
    rows.forEach((r) => {
      mapped[r.stage_code] = r.status;
    });
    return mapped;
  } catch {
    return {};
  }
}

function stageDoneCount(projectId) {
  const state = stageStateCache.value[projectId] || {};
  return STAGES.filter((s) => state[s.code] === "archived").length;
}

async function loadData() {
  loading.value = true;
  try {
    const [projectList, ruleList] = await Promise.all([listProjects(), listArchiveRules()]);
    projects.value = projectList;
    rules.value = ruleList;
    if (!rules.value.length) {
      ElMessage.error("未加载到归档规则，无法创建项目。请检查基础数据初始化。");
    }
    if (!createForm.value.project_type && rules.value.length) createForm.value.project_type = rules.value[0].project_type;

    const stageEntries = await Promise.all(
      projects.value.map(async (p) => [p.id, await loadStageMap(p.id)])
    );
    stageStateCache.value = Object.fromEntries(stageEntries);
    if (!selectedProjectId.value && projects.value.length) selectedProjectId.value = projects.value[0].id;
    if (isAdmin.value) adminRequests.value = await listAdminStageUnlockRequests();
  } catch (error) {
    ElMessage.error(error.message);
  } finally {
    loading.value = false;
  }
}

async function refreshProjectContext(projectId) {
  stageState.value = await loadStageMap(projectId);
  stageStateCache.value[projectId] = stageState.value;
  const detail = await getProject(projectId);
  projectFiles.value = detail.files || [];
}

watch(selectedProjectId, async (projectId) => {
  if (!projectId) return;
  await refreshProjectContext(projectId);
  selectedFiles.value = {};
  resetAllUploaders();
  currentStageCode.value = STAGES.find((s) => stageState.value[s.code] !== "archived")?.code || "05";
});

function onSelectStage(stageCode) {
  currentStageCode.value = stageCode;
  selectedFiles.value = {};
  resetAllUploaders();
}

function onSelectFile(kind, uploadFile) {
  if (currentStageLocked.value) return;
  selectedFiles.value = { ...selectedFiles.value, [kind]: uploadFile.raw || null };
  uploaderFileLists.value = { ...uploaderFileLists.value, [kind]: [uploadFile] };
  if (removedKinds.value[kind]) {
    const next = { ...removedKinds.value };
    delete next[kind];
    removedKinds.value = next;
  }
}

function onExceed(kind, files) {
  if (currentStageLocked.value) return;
  const file = files?.[0] || null;
  if (!file) return;
  selectedFiles.value = { ...selectedFiles.value, [kind]: file };
  uploaderFileLists.value = { ...uploaderFileLists.value, [kind]: [{ name: file.name, size: file.size, raw: file }] };
  ElMessage.info("已替换为最新选择的文件。");
}

function removeFile(kind) {
  if (currentStageLocked.value) return;
  selectedFiles.value = { ...selectedFiles.value, [kind]: null };
  removedKinds.value = { ...removedKinds.value, [kind]: true };
  resetUploader(kind);
}

function archiveCurrentStage() {
  if (!selectedProject.value || currentStageLocked.value) return;
  const missing = requiredKinds.value.filter((k) => !selectedFiles.value[k] && (!existingStageFiles.value[k] || removedKinds.value[k]));
  if (missing.length) {
    ElMessage.warning(`当前阶段仍缺少必填材料：${missing.join("、")}`);
    return;
  }
  showArchiveConfirm.value = true;
}

async function confirmArchiveCurrentStage() {
  if (!selectedProject.value || currentStageLocked.value) return;
  const uploadEntries = Object.entries(selectedFiles.value).filter(([, file]) => !!file);
  const hasExistingFiles = Object.keys(existingStageFiles.value).length > 0;
  if (!uploadEntries.length && !hasExistingFiles) {
    ElMessage.warning("当前没有新增文件。若需修改，请先移除目标文件后上传新版本。");
    return;
  }
  const payload = new FormData();
  payload.append("project_name", selectedProject.value.project_name);
  payload.append("project_code", selectedProject.value.project_code);
  payload.append("project_type", selectedProject.value.project_type);
  payload.append("division", selectedProject.value.division);
  payload.append("department", selectedProject.value.department);
  payload.append("owner_name", selectedProject.value.owner_name);
  payload.append("uploader_name", selectedProject.value.uploader_name);
  payload.append("uploader_contact", selectedProject.value.uploader_contact);
  payload.append("stage_code", currentStageCode.value);
  uploadEntries.forEach(([kind, file]) => {
    payload.append("file_kinds", kind);
    payload.append("files", file);
  });

  submitting.value = true;
  try {
    await archiveProject(payload);
    showArchiveConfirm.value = false;
    selectedFiles.value = {};
    removedKinds.value = {};
    resetAllUploaders();
    stageStateCache.value[selectedProject.value.id] = await loadStageMap(selectedProject.value.id);
    await refreshProjectContext(selectedProject.value.id);
    if (isAdmin.value) adminRequests.value = await listAdminStageUnlockRequests();
    ElMessage.success("当前阶段已归档并锁定。");
  } catch (error) {
    ElMessage.error(error.message);
  } finally {
    submitting.value = false;
  }
}

async function submitUnlockRequest() {
  if (!selectedProject.value) return;
  if (!unlockReason.value.trim()) {
    ElMessage.warning("请填写申请原因。");
    return;
  }
  try {
    await createStageUnlockRequest(selectedProject.value.id, currentStageCode.value, unlockReason.value.trim());
    unlockReason.value = "";
    showUnlockDialog.value = false;
    ElMessage.success("申请已提交，等待管理员审批。");
  } catch (error) {
    ElMessage.error(error.message);
  }
}

async function approveRequest(requestId) {
  try {
    await approveStageUnlockRequest(requestId, "同意解锁，可重新归档。");
    adminRequests.value = await listAdminStageUnlockRequests();
    if (selectedProjectId.value) {
      stageStateCache.value[selectedProjectId.value] = await loadStageMap(selectedProjectId.value);
      await refreshProjectContext(selectedProjectId.value);
    }
    ElMessage.success("已批准申请。");
  } catch (error) {
    ElMessage.error(error.message);
  }
}

async function rejectRequest(requestId) {
  try {
    await rejectStageUnlockRequest(requestId, "当前理由不满足解锁要求。");
    adminRequests.value = await listAdminStageUnlockRequests();
    ElMessage.success("已拒绝申请。");
  } catch (error) {
    ElMessage.error(error.message);
  }
}

async function adminUnlockCurrentStage() {
  if (!selectedProject.value) return;
  try {
    await adminUnlockStageDirect(selectedProject.value.id, currentStageCode.value);
    stageStateCache.value[selectedProject.value.id] = await loadStageMap(selectedProject.value.id);
    await refreshProjectContext(selectedProject.value.id);
    selectedFiles.value = {};
    removedKinds.value = {};
    resetAllUploaders();
    ElMessage.success("阶段已解锁，可继续修改并重新归档。");
  } catch (error) {
    ElMessage.error(error.message);
  }
}

async function openSnapshots() {
  if (!selectedProject.value) return;
  try {
    snapshots.value = await listStageSnapshots(selectedProject.value.id, currentStageCode.value);
    showSnapshotDialog.value = true;
  } catch (error) {
    ElMessage.error(error.message);
  }
}

async function handleDownloadSnapshot(snapshot) {
  if (!selectedProject.value) return;
  try {
    await downloadStageSnapshot(
      selectedProject.value.id,
      currentStageCode.value,
      snapshot.id,
      `stage-${snapshot.stage_code}-snapshot-v${snapshot.version}.zip`
    );
  } catch (error) {
    ElMessage.error(error.message);
  }
}

async function createProjectAndEnter() {
  const requiredFields = [
    ["project_name", "项目名称"],
    ["project_code", "项目编号"],
    ["project_type", "项目类型"],
    ["owner_name", "负责人"],
    ["division", "事业部"],
    ["department", "部门"],
    ["uploader_name", "上传人"],
    ["uploader_contact", "联系方式"]
  ];
  for (const [key, label] of requiredFields) {
    if (!String(createForm.value[key] || "").trim()) {
      ElMessage.warning(`${label}为必填项`);
      return;
    }
    createForm.value[key] = String(createForm.value[key]).trim();
  }
  if (!createForm.value.project_type) {
    ElMessage.warning("当前无可用项目类型，请先初始化归档规则。");
    return;
  }
  submitting.value = true;
  try {
    await createProject(createForm.value);
    showCreateDialog.value = false;
    await loadData();
    const created = projects.value.find((p) => p.project_code === createForm.value.project_code);
    if (created) selectedProjectId.value = created.id;
    ElMessage.success("项目已创建，请在右侧按阶段继续归档材料。");
  } catch (error) {
    ElMessage.error(error.message);
  } finally {
    submitting.value = false;
  }
}

onMounted(loadData);

function startStagePolling() {
  if (stagePollTimer.value) clearInterval(stagePollTimer.value);
  stagePollTimer.value = setInterval(async () => {
    if (!selectedProjectId.value) return;
    await refreshProjectContext(selectedProjectId.value);
  }, 5000);
}

onMounted(startStagePolling);

onUnmounted(() => {
  if (stagePollTimer.value) clearInterval(stagePollTimer.value);
});
</script>

<template>
  <div class="page" v-loading="loading">
    <el-card v-if="!projects.length" class="archive-empty-card">
      <el-empty description="当前没有可归档项目">
        <el-button type="primary" @click="showCreateDialog = true">新建项目并开始归档</el-button>
      </el-empty>
    </el-card>

    <el-row v-else :gutter="14">
      <el-col :span="8">
        <el-card class="archive-project-list dense-panel">
          <template #header>
            <div class="card-header">
              <span class="header-title"><el-icon><FolderChecked /></el-icon>归档项目列表</span>
              <el-button type="primary" @click="showCreateDialog = true">新建项目</el-button>
            </div>
          </template>
          <div class="task-stats">
            <button class="stat-pill active">全部 {{ filteredProjects.length }}</button>
            <button class="stat-pill warning">进行中 {{ filteredProjects.filter((p) => stageDoneCount(p.id) < 5).length }}</button>
            <button class="stat-pill success">已完成 {{ filteredProjects.filter((p) => stageDoneCount(p.id) === 5).length }}</button>
          </div>
          <div class="project-search-bar"><el-input v-model="projectFilters.name" placeholder="按项目名称搜索" clearable /></div>
          <div class="project-table-head"><span>项目</span><span>阶段</span><span>进度</span></div>
          <el-empty v-if="!filteredProjects.length" description="未找到项目，可新建项目" :image-size="64" />
          <div v-for="item in filteredProjects" :key="item.id" class="project-item dense-row" :class="{ active: selectedProjectId === item.id }" @click="selectedProjectId = item.id">
            <div class="project-col-main">
              <div class="project-name">{{ item.project_name }}</div>
              <div class="project-code">{{ item.project_code }}</div>
            </div>
            <div class="project-col-stage">S{{ (stageDoneCount(item.id) + 1) > 5 ? 5 : (stageDoneCount(item.id) + 1) }}</div>
            <div class="project-col-progress">
              <div class="progress-text">{{ stageDoneCount(item.id) }}/5</div>
              <el-progress :percentage="Math.round(stageDoneCount(item.id) * 20)" :stroke-width="6" :show-text="false" />
            </div>
          </div>
        </el-card>
      </el-col>

      <el-col :span="16">
        <el-card class="archive-stage-card dense-panel" v-if="selectedProject">
          <template #header>
            <div class="card-header">
              <div>
                <span class="header-title"><el-icon><FolderChecked /></el-icon>{{ selectedProject.project_name }}</span>
                <div class="project-code">项目编号 {{ selectedProject.project_code }}</div>
              </div>
              <div class="header-actions">
                <el-tag :type="stageTagType(currentStageStatus)">当前阶段：{{ stageLabel(currentStageStatus) }}</el-tag>
                <el-button size="small" plain @click="refreshProjectContext(selectedProject.id)">刷新状态</el-button>
                <el-button size="small" type="primary" :disabled="currentStageLocked" @click="archiveCurrentStage">阶段归档</el-button>
                <el-button size="small" plain @click="openSnapshots">快照历史</el-button>
                <el-button v-if="currentStageLocked && !isAdmin" size="small" type="warning" plain @click="showUnlockDialog = true">申请修改</el-button>
                <el-button v-if="currentStageLocked && isAdmin" size="small" type="warning" plain @click="adminUnlockCurrentStage">直接修改</el-button>
              </div>
            </div>
          </template>

          <div class="stage-timeline compact">
            <div v-for="stage in STAGES" :key="stage.code" class="stage-node" :class="{ active: currentStageCode === stage.code, locked: (stageState[stage.code] || 'draft') === 'archived' }" @click="onSelectStage(stage.code)">
              <div class="stage-code">{{ stage.code }}</div>
              <div class="stage-name">{{ stage.name }}</div>
              <el-tag size="small" :type="stageTagType(stageState[stage.code] || 'draft')">{{ stageLabel(stageState[stage.code] || "draft") }}</el-tag>
            </div>
          </div>

          <div class="rule-inline mt12" v-if="selectedRule">
            当前规则：必传 {{ requiredKinds.length }} 项，可选 {{ optionalKinds.length }} 项，格式 {{ selectedRule.allowed_extensions.join("/") }}，单文件 ≤ {{ selectedRule.max_file_size_mb }}MB
          </div>

          <el-tabs>
            <el-tab-pane :label="`必填材料（${requiredKinds.length}）`">
              <div class="upload-group">
                <div v-for="kind in requiredKinds" :key="kind" class="upload-item required dense-upload-row">
                  <div class="upload-meta">
                    <div class="upload-kind">{{ kind }} <el-tag size="small" type="danger">必填</el-tag></div>
                    <div class="upload-rule">格式 {{ selectedRule?.allowed_extensions.join("/") }} ｜ ≤ {{ selectedRule?.max_file_size_mb }}MB</div>
                  </div>
                  <div class="upload-actions">
                    <el-upload :key="uploaderKey(kind)" :disabled="currentStageLocked" :auto-upload="false" :limit="1" :show-file-list="false" :file-list="getUploaderFileList(kind)" :on-exceed="(files) => onExceed(kind, files)" :on-change="(file) => onSelectFile(kind, file)">
                      <el-button :disabled="currentStageLocked">上传</el-button>
                    </el-upload>
                    <div class="upload-file" :class="{ empty: displayStageFilename(kind) === '未上传' }">{{ displayStageFilename(kind) }}</div>
                    <el-button v-if="(selectedFiles[kind] || existingStageFiles[kind]) && !currentStageLocked" link type="danger" @click="removeFile(kind)">移除</el-button>
                  </div>
                </div>
              </div>
            </el-tab-pane>
            <el-tab-pane :label="`选填材料（${optionalKinds.length}）`">
              <div class="upload-group">
                <div v-for="kind in optionalKinds" :key="kind" class="upload-item optional dense-upload-row">
                  <div class="upload-meta">
                    <div class="upload-kind">{{ kind }} <el-tag size="small" type="info">选填</el-tag></div>
                    <div class="upload-rule">格式 {{ selectedRule?.allowed_extensions.join("/") }} ｜ ≤ {{ selectedRule?.max_file_size_mb }}MB</div>
                  </div>
                  <div class="upload-actions">
                    <el-upload :key="uploaderKey(kind)" :disabled="currentStageLocked" :auto-upload="false" :limit="1" :show-file-list="false" :file-list="getUploaderFileList(kind)" :on-exceed="(files) => onExceed(kind, files)" :on-change="(file) => onSelectFile(kind, file)">
                      <el-button :disabled="currentStageLocked">上传</el-button>
                    </el-upload>
                    <div class="upload-file" :class="{ empty: displayStageFilename(kind) === '未上传' }">{{ displayStageFilename(kind) }}</div>
                    <el-button v-if="(selectedFiles[kind] || existingStageFiles[kind]) && !currentStageLocked" link type="danger" @click="removeFile(kind)">移除</el-button>
                  </div>
                </div>
              </div>
            </el-tab-pane>
          </el-tabs>
        </el-card>
      </el-col>
    </el-row>

    <el-card v-if="isAdmin" class="mt16">
      <template #header><span class="header-title"><el-icon><FolderChecked /></el-icon>阶段修改申请审批</span></template>
      <el-table :data="adminRequests.filter((r) => r.status === 'pending')" border>
        <el-table-column prop="project_id" label="项目ID" min-width="200" />
        <el-table-column prop="stage_code" label="阶段" width="70" />
        <el-table-column prop="reason" label="申请原因" min-width="240" />
        <el-table-column prop="requester_user_id" label="申请人" min-width="120" />
        <el-table-column label="操作" width="160">
          <template #default="{ row }">
            <el-button size="small" type="success" plain @click="approveRequest(row.id)">同意</el-button>
            <el-button size="small" type="danger" plain @click="rejectRequest(row.id)">拒绝</el-button>
          </template>
        </el-table-column>
      </el-table>
    </el-card>

    <el-dialog v-model="showCreateDialog" title="新建项目并开始归档" width="680px">
      <el-form label-width="92px">
        <el-row :gutter="12">
          <el-col :span="12"><el-form-item label="项目名称" required><el-input v-model="createForm.project_name" /></el-form-item></el-col>
          <el-col :span="12"><el-form-item label="项目编号" required><el-input v-model="createForm.project_code" /></el-form-item></el-col>
        </el-row>
        <el-row :gutter="12">
          <el-col :span="12"><el-form-item label="项目类型" required><el-select v-model="createForm.project_type"><el-option v-for="rule in rules" :key="rule.id" :label="rule.project_type" :value="rule.project_type" /></el-select></el-form-item></el-col>
          <el-col :span="12"><el-form-item label="负责人" required><el-input v-model="createForm.owner_name" /></el-form-item></el-col>
        </el-row>
        <el-row :gutter="12">
          <el-col :span="12"><el-form-item label="事业部" required><el-input v-model="createForm.division" /></el-form-item></el-col>
          <el-col :span="12"><el-form-item label="部门" required><el-input v-model="createForm.department" /></el-form-item></el-col>
        </el-row>
        <el-row :gutter="12">
          <el-col :span="12"><el-form-item label="上传人" required><el-input v-model="createForm.uploader_name" /></el-form-item></el-col>
          <el-col :span="12"><el-form-item label="联系方式" required><el-input v-model="createForm.uploader_contact" /></el-form-item></el-col>
        </el-row>
      </el-form>
      <template #footer>
        <el-button @click="showCreateDialog = false">取消</el-button>
        <el-button type="primary" :loading="submitting" :disabled="!createForm.project_type || !rules.length" @click="createProjectAndEnter">创建并进入</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="showArchiveConfirm" title="确认阶段归档" width="520px">
      <p>确认后当前阶段将锁定为“已归档”，普通用户如需修改需走审批流程。</p>
      <p>项目：{{ selectedProject?.project_name }} ｜ 阶段：{{ currentStageCode }}</p>
      <template #footer>
        <el-button @click="showArchiveConfirm = false">取消</el-button>
        <el-button type="primary" :loading="submitting" @click="confirmArchiveCurrentStage">确认归档</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="showUnlockDialog" title="申请修改已归档阶段" width="520px">
      <el-input v-model="unlockReason" type="textarea" :rows="4" placeholder="请填写申请修改原因（将提交管理员审批）" />
      <template #footer>
        <el-button @click="showUnlockDialog = false">取消</el-button>
        <el-button type="primary" @click="submitUnlockRequest">提交申请</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="showSnapshotDialog" title="阶段快照历史" width="860px">
      <el-table :data="snapshots" border>
        <el-table-column prop="version" label="版本" width="80" />
        <el-table-column prop="stage_code" label="阶段" width="80" />
        <el-table-column prop="created_by_user_id" label="操作人" min-width="140" />
        <el-table-column prop="created_at" label="生成时间" min-width="180" />
        <el-table-column label="文件数" width="90">
          <template #default="{ row }">{{ row.file_manifest?.length || 0 }}</template>
        </el-table-column>
        <el-table-column label="操作" width="120">
          <template #default="{ row }">
            <el-button size="small" type="primary" plain @click="handleDownloadSnapshot(row)">下载zip</el-button>
          </template>
        </el-table-column>
      </el-table>
    </el-dialog>
  </div>
</template>
