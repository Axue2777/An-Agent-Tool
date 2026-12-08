const { contextBridge, ipcRenderer } = require('electron')

// 每个方法只执行一项明确操作，不暴露通用文件系统或任意 IPC。
contextBridge.exposeInMainWorld('agentDesktop', {
  saveArtifact: (relativeUrl, filename) =>
    ipcRenderer.invoke('save-artifact', relativeUrl, filename),
  getPermissionMode: () => ipcRenderer.invoke('get-permission-mode'),
  setPermissionMode: mode => ipcRenderer.invoke('set-permission-mode', mode),
  getTheme: () => ipcRenderer.invoke('get-theme'),
  saveTheme: (colors, opacity, colorOpacities) =>
    ipcRenderer.invoke('save-theme', colors, opacity, colorOpacities),
  chooseThemeImage: () => ipcRenderer.invoke('choose-theme-image'),
  clearThemeImage: () => ipcRenderer.invoke('clear-theme-image'),
  openBackendLogs: () => ipcRenderer.invoke('open-backend-logs'),
  // 先取得绑定本次操作的评分，再按权限模式执行或等待用户确认。
  assessWorkspaceAction: (conversationId, args, taskId) =>
    ipcRenderer.invoke('assess-workspace-action', conversationId, args, taskId),
  workspaceAction: (conversationId, args, provider, taskId, assessmentId, approved) =>
    ipcRenderer.invoke('workspace-action', conversationId, args, provider, taskId, assessmentId, approved),
  cancelWorkspaceTask: taskId => ipcRenderer.invoke('cancel-workspace-task', taskId),
  pickWorkspaceFile: conversationId => ipcRenderer.invoke('pick-workspace-file', conversationId),
  assessPickedWorkspaceFile: (conversationId, token, purpose) =>
    ipcRenderer.invoke('assess-picked-workspace-file', conversationId, token, purpose),
  readPickedWorkspaceFile: (conversationId, token, purpose, assessmentId, approved) =>
    ipcRenderer.invoke('read-picked-workspace-file', conversationId, token, purpose, assessmentId, approved),
  saveProjectToWorkspace: (manifestUrl, purpose, chatId) =>
    ipcRenderer.invoke('save-project-to-workspace', manifestUrl, purpose, chatId),
  chooseProject: chatId => ipcRenderer.invoke('choose-project', chatId),
  getProject: chatId => ipcRenderer.invoke('get-project', chatId),
  clearProject: chatId => ipcRenderer.invoke('clear-project', chatId),
  createDevSession: chatId => ipcRenderer.invoke('create-dev-session', chatId),
  getDevSession: chatId => ipcRenderer.invoke('get-dev-session', chatId),
  reviewDevSession: chatId => ipcRenderer.invoke('review-dev-session', chatId),
  applyDevSession: chatId => ipcRenderer.invoke('apply-dev-session', chatId),
  discardDevSession: chatId => ipcRenderer.invoke('discard-dev-session', chatId),
  inspectGit: chatId => ipcRenderer.invoke('inspect-git', chatId),
  readGitDiff: chatId => ipcRenderer.invoke('read-git-diff', chatId),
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
