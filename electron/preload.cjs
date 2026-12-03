const { contextBridge, ipcRenderer } = require('electron')

// 每个方法只执行一项明确操作，不暴露通用文件系统或任意 IPC。
contextBridge.exposeInMainWorld('agentDesktop', {
  saveArtifact: (relativeUrl, filename) =>
    ipcRenderer.invoke('save-artifact', relativeUrl, filename),
  copyExistingFile: () => ipcRenderer.invoke('copy-existing-file'),
  getWorkspace: () => ipcRenderer.invoke('get-workspace'),
  getTheme: () => ipcRenderer.invoke('get-theme'),
  saveTheme: (color, opacity) => ipcRenderer.invoke('save-theme', color, opacity),
  chooseThemeImage: () => ipcRenderer.invoke('choose-theme-image'),
  clearThemeImage: () => ipcRenderer.invoke('clear-theme-image'),
  chooseWorkspace: () => ipcRenderer.invoke('choose-workspace'),
  openBackendLogs: () => ipcRenderer.invoke('open-backend-logs'),
  // 每次模型提出的文件操作都由主进程再次检查并向用户确认。
  workspaceAction: (conversationId, args, provider, taskId) =>
    ipcRenderer.invoke('workspace-action', conversationId, args, provider, taskId),
  cancelWorkspaceTask: taskId => ipcRenderer.invoke('cancel-workspace-task', taskId),
  readWorkspaceFile: (conversationId, purpose, provider) =>
    ipcRenderer.invoke('read-workspace-file', conversationId, purpose, provider),
  pickWorkspaceFile: conversationId => ipcRenderer.invoke('pick-workspace-file', conversationId),
  readPickedWorkspaceFile: (conversationId, token, purpose) =>
    ipcRenderer.invoke('read-picked-workspace-file', conversationId, token, purpose),
  saveToWorkspace: (relativeUrl, filename, purpose) =>
    ipcRenderer.invoke('save-to-workspace', relativeUrl, filename, purpose),
  saveProjectToWorkspace: (manifestUrl, purpose, chatId) =>
    ipcRenderer.invoke('save-project-to-workspace', manifestUrl, purpose, chatId),
  chooseProject: chatId => ipcRenderer.invoke('choose-project', chatId),
  getProject: chatId => ipcRenderer.invoke('get-project', chatId),
  clearProject: chatId => ipcRenderer.invoke('clear-project', chatId),
  readProject: (chatId, purpose, provider) =>
    ipcRenderer.invoke('read-project', chatId, purpose, provider),
  previewProjectChanges: (chatId, url) =>
    ipcRenderer.invoke('preview-project-changes', chatId, url),
  applyProjectChanges: (chatId, url, purpose) =>
    ipcRenderer.invoke('apply-project-changes', chatId, url, purpose),
  listProjectCheckpoints: chatId => ipcRenderer.invoke('list-project-checkpoints', chatId),
  restoreProjectCheckpoint: (chatId, checkpointId) =>
    ipcRenderer.invoke('restore-project-checkpoint', chatId, checkpointId),
  runProjectChecks: chatId => ipcRenderer.invoke('run-project-checks', chatId),
})
