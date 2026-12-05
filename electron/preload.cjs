const { contextBridge, ipcRenderer } = require('electron')

// 每个方法只执行一项明确操作，不暴露通用文件系统或任意 IPC。
contextBridge.exposeInMainWorld('agentDesktop', {
  saveArtifact: (relativeUrl, filename) =>
    ipcRenderer.invoke('save-artifact', relativeUrl, filename),
  copyExistingFile: () => ipcRenderer.invoke('copy-existing-file'),
  getWorkspace: () => ipcRenderer.invoke('get-workspace'),
  getPermissionMode: () => ipcRenderer.invoke('get-permission-mode'),
  setPermissionMode: mode => ipcRenderer.invoke('set-permission-mode', mode),
  getTheme: () => ipcRenderer.invoke('get-theme'),
  saveTheme: (color, opacity) => ipcRenderer.invoke('save-theme', color, opacity),
  chooseThemeImage: () => ipcRenderer.invoke('choose-theme-image'),
  clearThemeImage: () => ipcRenderer.invoke('clear-theme-image'),
  chooseWorkspace: () => ipcRenderer.invoke('choose-workspace'),
  openBackendLogs: () => ipcRenderer.invoke('open-backend-logs'),
  // 先取得绑定本次操作的评分，再按权限模式执行或等待用户确认。
  assessWorkspaceAction: (conversationId, args, taskId) =>
    ipcRenderer.invoke('assess-workspace-action', conversationId, args, taskId),
  workspaceAction: (conversationId, args, provider, taskId, assessmentId, approved) =>
    ipcRenderer.invoke('workspace-action', conversationId, args, provider, taskId, assessmentId, approved),
  cancelWorkspaceTask: taskId => ipcRenderer.invoke('cancel-workspace-task', taskId),
  readWorkspaceFile: (conversationId, purpose, provider) =>
    ipcRenderer.invoke('read-workspace-file', conversationId, purpose, provider),
  pickWorkspaceFile: conversationId => ipcRenderer.invoke('pick-workspace-file', conversationId),
  assessPickedWorkspaceFile: (conversationId, token, purpose) =>
    ipcRenderer.invoke('assess-picked-workspace-file', conversationId, token, purpose),
  readPickedWorkspaceFile: (conversationId, token, purpose, assessmentId, approved) =>
    ipcRenderer.invoke('read-picked-workspace-file', conversationId, token, purpose, assessmentId, approved),
  saveToWorkspace: (relativeUrl, filename, purpose) =>
    ipcRenderer.invoke('save-to-workspace', relativeUrl, filename, purpose),
  saveProjectToWorkspace: (manifestUrl, purpose, chatId) =>
    ipcRenderer.invoke('save-project-to-workspace', manifestUrl, purpose, chatId),
  chooseProject: chatId => ipcRenderer.invoke('choose-project', chatId),
  getProject: chatId => ipcRenderer.invoke('get-project', chatId),
  clearProject: chatId => ipcRenderer.invoke('clear-project', chatId),
  readProject: (chatId, purpose, provider, assessmentId, approved) =>
    ipcRenderer.invoke('read-project', chatId, purpose, provider, assessmentId, approved),
  previewProjectChanges: (chatId, url) =>
    ipcRenderer.invoke('preview-project-changes', chatId, url),
  applyProjectChanges: (chatId, url, purpose) =>
    ipcRenderer.invoke('apply-project-changes', chatId, url, purpose),
  listProjectCheckpoints: chatId => ipcRenderer.invoke('list-project-checkpoints', chatId),
  restoreProjectCheckpoint: (chatId, checkpointId) =>
    ipcRenderer.invoke('restore-project-checkpoint', chatId, checkpointId),
  runProjectChecks: chatId => ipcRenderer.invoke('run-project-checks', chatId),
})
