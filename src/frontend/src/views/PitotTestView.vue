<template>
  <div class="pitot-test-view">
    <!-- 顶部工具栏 -->
    <div class="toolbar">
      <div class="toolbar-left">
        <el-button type="primary" :disabled="store.isRunning" @click="showSettingsDialog = true">
          <el-icon><Setting /></el-icon> 设置
        </el-button>
        <el-button
          type="info"
          plain
          :disabled="!hasAnyResults"
          @click="handleExportAllCSV"
        >
          导出 CSV
        </el-button>
        <el-button type="success" :disabled="store.isRunning || store.isStarting" @click="store.startTest()">
          启动测试
        </el-button>
        <el-button
          v-if="!store.isPaused"
          type="warning"
          :disabled="!store.isRunning"
          @click="store.pauseTest()"
        >
          暂停
        </el-button>
        <el-button v-if="store.isPaused" type="success" @click="store.resumeTest()">恢复</el-button>
        <el-button type="danger" :disabled="!store.isRunning" @click="store.stopTest()">停止</el-button>
      </div>
      <!-- 统一进度条 -->
      <div v-if="store.isRunning && store.progress" class="toolbar-progress">
        <el-progress
          :percentage="Math.round(store.progress.progress)"
          :stroke-width="10"
          color="#00f5ff"
        />
        <div class="test-progress-meta">
          <span class="meta-item">{{ store.progress.completedPoints }} / {{ store.progress.totalPoints }} 点</span>
          <span class="meta-item phase-badge" :class="store.progress.phase || 'acquiring'">{{ phaseLabel }}</span>
          <span v-if="store.config.layout.pattern === TraversalPattern.FAN" class="meta-item">R={{ store.progress.currentX.toFixed(1) }}mm  θ={{ store.progress.currentY.toFixed(1) }}°</span>
          <span v-else class="meta-item">X={{ store.progress.currentX.toFixed(1) }}mm  Y={{ store.progress.currentY.toFixed(1) }}mm</span>
        </div>
      </div>
      <div class="toolbar-right">
        <span class="probe-count">{{ store.enabledProbes.length }} 根皮托管</span>
        <el-button
          :type="isRecording ? 'danger' : 'primary'"
          size="small"
          @click="isRecording ? handleStopRecording() : handleStartRecording()"
        >
          {{ isRecording ? '停止保存' : '实时保存' }}
        </el-button>
        <span class="status-text">{{ store.statusText }}</span>
      </div>
    </div>

    <!-- 错误信息 -->
    <div v-if="store.lastError" class="error-bar">
      <el-alert :title="store.lastError" type="error" :closable="true" show-icon @close="store.clearError()" />
    </div>

    <!-- 主内容区：左布点预览 + 右探针卡片堆叠 -->
    <div class="main-content">
      <!-- 左侧：布点预览与控制 -->
      <GlassCard title="布点预览与控制" icon="🗺️" class="preview-section">
        <template #actions>
          <span class="grid-hint">
            <span class="pulse-dot" />
            交互测点网格
          </span>
        </template>

        <div class="point-legend">
          <span class="legend-item"><span class="legend-dot pending" />待测</span>
          <span class="legend-item"><span class="legend-dot moving" />移动</span>
          <span class="legend-item"><span class="legend-dot waiting" />稳定</span>
          <span class="legend-item"><span class="legend-dot acquiring" />采集</span>
          <span class="legend-item"><span class="legend-dot completed" />完成</span>
        </div>

        <div class="canvas-wrapper">
          <canvas ref="pointCanvasRef" class="point-canvas" width="440" height="320" />
          <div v-if="previewPoints.length > 10000" class="point-count-warning">
            ⚠ 布点数量 {{ previewPoints.length }} 较大，测试耗时可能很长
          </div>
        </div>

        <!-- 进度看板 -->
        <div class="progress-dashboard">
          <div class="progress-row">
            <span class="progress-label">总规划测试点:</span>
            <span class="progress-value mono-num">{{ previewPoints.length }} 点</span>
          </div>
          <div class="progress-row">
            <span class="progress-label">当前扫描进程:</span>
            <span class="progress-value mono-num accent">{{ completedPoints }} / {{ previewPoints.length }} ({{ progressPercentage }}%)</span>
          </div>
          <div class="progress-bar-track">
            <div class="progress-bar-fill" :style="{ width: progressPercentage + '%' }" />
          </div>

          <div v-if="timingInfo" class="timing-rows">
            <div class="progress-row">
              <span class="progress-label">预估总时长:</span>
              <span class="progress-value mono-num">{{ formatDuration(timingInfo.estimatedTotalMs) }}</span>
            </div>
            <div class="timing-sub">
              每点 移动 {{ formatSpan(timingInfo.estMoveMsPerPoint) }} + 驻留 {{ formatSpan(timingInfo.estDwellMsPerPoint) }} + 采样 {{ formatSpan(timingInfo.estSampleMsPerPoint) }}
              <span v-if="timingInfo.sampleHz > 0">
                （设备采样频率 {{ formatSamplingRate(timingInfo.sampleHz) }}）
              </span>
            </div>
            <div class="progress-row">
              <span class="progress-label">实际已用:</span>
              <span class="progress-value mono-num" :class="{ overrun: timingOverrun }">
                {{ formatDuration(store.liveElapsedMs) }}
              </span>
            </div>
            <div class="timing-sub">
              移动 {{ formatSpan(timingInfo.actualMoveMs) }} / 驻留 {{ formatSpan(timingInfo.actualDwellMs) }}
              / 采样 {{ formatSpan(timingInfo.actualSampleMs) }}（已测 {{ timingInfo.actualPoints }} 点）
            </div>
            <div class="progress-row">
              <span class="progress-label">剩余预估:</span>
              <span class="progress-value mono-num accent">{{ timingRemainingText }}</span>
            </div>
          </div>
        </div>
      </GlassCard>

      <!-- 右侧：皮托管卡片堆叠 -->
      <div class="probes-stack">
        <div
          v-for="probe in store.config.probes"
          :key="probe.probeId"
          class="probe-card-wrapper"
          :class="{ disabled: !probe.enabled }"
        >
          <GlassCard :title="probeLabel(probe.probeId)" icon="🧭">
            <template #actions>
              <span class="method-indicator" :class="methodClass(probe.probeId)">
                <span class="method-dot" />
                <span class="method-text">{{ methodText(probe.probeId) }}</span>
              </span>
              <el-tooltip :content="store.isRunning ? '运行中不可切换' : '启用/禁用探针'" placement="top">
                <el-switch v-model="probe.enabled" :disabled="store.isRunning" size="small" />
              </el-tooltip>
            </template>

            <!-- 原始压力测量 -->
            <div class="raw-section">
              <div class="section-label">
                <span class="label-dot indigo" /> 原始压力/温度 (Raw)
              </div>
              <div class="raw-grid">
                <div class="raw-cell">
                  <div class="cell-label">Pt 总压 (Pa)</div>
                  <ValueDisplay :value="getProbeRaw(probe.probeId)?.pt" :precision="getChPrecision(probe.probeId, PitotChannelRole.PT)" color="#b829ff" />
                </div>
                <div class="raw-cell">
                  <div class="cell-label">Ps 静压 (Pa)</div>
                  <ValueDisplay :value="getProbeRaw(probe.probeId)?.ps" :precision="getChPrecision(probe.probeId, PitotChannelRole.PS)" color="#00f5ff" />
                </div>
                <div class="raw-cell">
                  <div class="cell-label">P∞ 大气压 (Pa)</div>
                  <ValueDisplay :value="getProbeRaw(probe.probeId)?.pAtm" :precision="getAtmPrecision(probe.pAtmSource)" color="#00ff88" />
                </div>
                <div class="raw-cell">
                  <div class="cell-label">T∞ 气流静温 (°C)</div>
                  <ValueDisplay :value="getProbeRaw(probe.probeId)?.tAtm" :precision="getAtmPrecision(probe.tAtmSource)" color="#00aaff" />
                </div>
              </div>
            </div>

            <!-- 流速解析结果 -->
            <div class="interp-section">
              <div class="section-label">
                <span class="label-dot emerald" /> 皮托管流速解析 (Pitot)
              </div>
              <div class="interp-grid">
                <div class="interp-cell">
                  <div class="interp-label"><span class="label-dot red" /> 流速 V</div>
                  <ValueDisplay :value="getProbeInterp(probe.probeId)?.velocityProbe" :precision="2" color="#ff6b6b" unit="m/s" />
                </div>
                <div class="interp-cell">
                  <div class="interp-label"><span class="label-dot green" /> 马赫数 Ma</div>
                  <ValueDisplay :value="getProbeInterp(probe.probeId)?.machProbe" :precision="4" color="#00ff88" />
                </div>
                <div class="interp-cell">
                  <div class="interp-label"><span class="label-dot orange" /> 冲击压 Pt-Ps</div>
                  <ValueDisplay :value="getProbeInterp(probe.probeId)?.impactPressure" :precision="3" color="#ffaa00" unit="Pa" />
                </div>
                <div class="interp-cell">
                  <div class="interp-label"><span class="label-dot orange" /> 动压 q</div>
                  <ValueDisplay :value="getProbeInterp(probe.probeId)?.dynamicPressure" :precision="3" color="#ffaa00" unit="Pa" />
                </div>
                <div class="interp-cell">
                  <div class="interp-label"><span class="label-dot magenta" /> 密度 ρ</div>
                  <ValueDisplay :value="getProbeInterp(probe.probeId)?.density" :precision="4" color="#b829ff" unit="kg/m³" />
                </div>
                <div class="interp-cell">
                  <div class="interp-label"><span class="label-dot cyan" /> 静温 Ts</div>
                  <ValueDisplay :value="getProbeInterp(probe.probeId)?.satProbe" :precision="2" color="#00f5ff" unit="K" />
                </div>
                <div class="interp-cell">
                  <div class="interp-label"><span class="label-dot teal" /> 声速 c</div>
                  <ValueDisplay :value="getProbeInterp(probe.probeId)?.soundSpeed" :precision="2" color="#00aaff" unit="m/s" />
                </div>
                <div class="interp-cell">
                  <div class="interp-label"><span class="label-dot orange" /> 绝对总压 Pt</div>
                  <ValueDisplay :value="getProbeInterp(probe.probeId)?.ptAbs" :precision="3" color="#ffaa00" unit="Pa" />
                </div>
                <div class="interp-cell">
                  <div class="interp-label"><span class="label-dot teal" /> 绝对静压 Ps</div>
                  <ValueDisplay :value="getProbeInterp(probe.probeId)?.psAbs" :precision="3" color="#00aaff" unit="Pa" />
                </div>
              </div>
              <div v-if="getProbeInterp(probe.probeId)?.errorMsg" class="interp-error">
                {{ getProbeInterp(probe.probeId)?.errorMsg }}
              </div>
            </div>
          </GlassCard>
        </div>
      </div>
    </div>

    <!-- ==================== 设置弹窗 ==================== -->
    <el-dialog v-model="showSettingsDialog" title="皮托管测试设置" width="720px" :append-to-body="true" top="5vh" class="settings-dialog pitot-settings-dialog">
      <el-tabs>
        <!-- 测试配置 -->
        <el-tab-pane label="测试配置">
          <div class="settings-section">
            <div class="section-title">📝 基本信息</div>
            <el-form label-width="70px" size="small" class="compact-form">
              <el-form-item label="测试名称">
                <el-input v-model="store.config.name" placeholder="皮托管移位测试" style="width: 320px" />
              </el-form-item>
            </el-form>
          </div>

          <div class="settings-section">
            <div class="section-title">📍 布点配置</div>
            <el-form label-width="70px" size="small" class="compact-form">
              <el-form-item label="布点模式">
                <el-select v-model="store.config.layout.pattern" style="width: 160px">
                  <el-option
                    v-for="(label, key) in TraversalPatternLabels"
                    :key="key"
                    :label="label"
                    :value="key"
                  />
                </el-select>
              </el-form-item>
            </el-form>

            <!-- 矩形布点 -->
            <template v-if="store.config.layout.pattern === TraversalPattern.RECTANGLE && store.config.layout.rectangle">
              <div class="form-row">
                <div class="form-group">
                  <label class="group-label">X范围</label>
                  <div class="range-inputs">
                    <el-input-number v-model="store.config.layout.rectangle.xMin" :step="5" size="small" style="width:90px" />
                    <span class="range-separator">~</span>
                    <el-input-number v-model="store.config.layout.rectangle.xMax" :step="5" size="small" style="width:90px" />
                  </div>
                </div>
              </div>
              <div class="form-row">
                <div class="form-group">
                  <label class="group-label">Y范围</label>
                  <div class="range-inputs">
                    <el-input-number v-model="store.config.layout.rectangle.yMin" :step="5" size="small" style="width:90px" />
                    <span class="range-separator">~</span>
                    <el-input-number v-model="store.config.layout.rectangle.yMax" :step="5" size="small" style="width:90px" />
                  </div>
                </div>
              </div>
              <div class="form-row">
                <div class="form-group">
                  <label class="group-label">X步长</label>
                  <el-input-number v-model="rectXStep" :min="1" :step="1" size="small" style="width:100px" />
                </div>
                <div class="form-group">
                  <label class="group-label">Y步长</label>
                  <el-input-number v-model="rectYStep" :min="1" :step="1" size="small" style="width:100px" />
                </div>
              </div>
            </template>

            <!-- 直线布点（单轴） -->
            <template v-if="store.config.layout.pattern === TraversalPattern.LINE && store.config.layout.line">
              <div class="form-row">
                <div class="form-group">
                  <label class="group-label">步长</label>
                  <el-input-number v-model="store.config.layout.line.step" :min="0.1" :step="1" size="small" style="width:100px" />
                </div>
              </div>
              <div class="form-row">
                <div class="form-group">
                  <label class="group-label">范围</label>
                  <div class="range-inputs">
                    <el-input-number v-model="store.config.layout.line.start" :step="1" size="small" style="width:110px" />
                    <span class="range-separator">~</span>
                    <el-input-number v-model="store.config.layout.line.end" :step="1" size="small" style="width:110px" />
                  </div>
                </div>
              </div>
            </template>

            <!-- 扇形布点 -->
            <template v-if="store.config.layout.pattern === TraversalPattern.FAN && store.config.layout.fan">
              <div class="form-row">
                <div class="form-group">
                  <label class="group-label">R 范围</label>
                  <div class="range-inputs">
                    <el-input-number v-model="store.config.layout.fan.rSteps[0].start" :step="5" size="small" style="width:90px" />
                    <span class="range-separator">~</span>
                    <el-input-number v-model="store.config.layout.fan.rSteps[0].end" :step="5" size="small" style="width:90px" />
                  </div>
                </div>
              </div>
              <div class="form-row">
                <div class="form-group">
                  <label class="group-label">θ 范围</label>
                  <div class="range-inputs">
                    <el-input-number v-model="store.config.layout.fan.thetaSteps[0].start" :step="15" size="small" style="width:90px" />
                    <span class="range-separator">~</span>
                    <el-input-number v-model="store.config.layout.fan.thetaSteps[0].end" :step="15" size="small" style="width:90px" />
                  </div>
                </div>
              </div>
              <div class="form-row">
                <div class="form-group">
                  <label class="group-label">R 步长</label>
                  <el-input-number v-model="fanRStep" :min="1" :step="1" size="small" style="width:100px" />
                </div>
                <div class="form-group">
                  <label class="group-label">θ 步长</label>
                  <el-input-number v-model="fanThetaStep" :min="1" :step="1" size="small" style="width:100px" />
                </div>
              </div>
            </template>

            <!-- 自定义布点 -->
            <template v-if="store.config.layout.pattern === TraversalPattern.CUSTOM">
              <div class="custom-points-editor">
                <div
                  v-for="(pt, i) in customPoints"
                  :key="i"
                  class="custom-point-row"
                >
                  <span class="cp-index">{{ i + 1 }}</span>
                  <el-input-number v-model="pt.x" :step="1" size="small" style="width:110px" />
                  <el-input-number v-model="pt.y" :step="1" size="small" style="width:110px" />
                  <el-button size="small" type="danger" plain @click="removeCustomPoint(i)">删除</el-button>
                </div>
                <el-button size="small" type="primary" plain @click="addCustomPoint">+ 添加点</el-button>
              </div>
            </template>
          </div>

          <div class="settings-section">
            <div class="section-title">📊 采集参数</div>
            <div class="form-row">
              <div class="form-group">
                <label class="group-label">驻留时间</label>
                <el-input-number v-model="store.config.dwellTimeMs" :min="100" :step="100" size="small" style="width:100px" />
                <span class="unit-label">ms</span>
              </div>
              <div class="form-group">
                <label class="group-label">采样次数</label>
                <el-input-number v-model="store.config.samplesPerPoint" :min="1" :max="100" size="small" style="width:100px" />
              </div>
              <div class="form-group">
                <label class="group-label">运动超时</label>
                <el-input-number v-model="store.config.motionTimeoutMs" :min="1000" :step="1000" size="small" style="width:100px" />
                <span class="unit-label">ms</span>
              </div>
              <div class="form-group">
                <label class="group-label">数据模式</label>
                <el-switch
                  v-model="store.config.dataMode"
                  :active-value="PITOT_DATA_MODE.RAW"
                  :inactive-value="PITOT_DATA_MODE.AVERAGE"
                  active-text="原始数据"
                  inactive-text="平均"
                  :disabled="store.isRunning"
                />
              </div>
            </div>
            <div class="form-row" style="margin-top: 8px">
              <div class="form-group" style="flex: 1">
                <label class="group-label">保存路径</label>
                <el-input v-model="store.config.savePath" placeholder="默认 ~/.yx-daq/recordings/" size="small" clearable>
                  <template #append>
                    <el-button :icon="FolderOpened" class="browse-save-btn" @click="browseSavePath" />
                  </template>
                </el-input>
              </div>
              <div class="form-group" style="flex: 1">
                <label class="group-label">文件名</label>
                <el-input v-model="store.config.saveFileName" placeholder="PitotTraversal-xxx" size="small" clearable />
              </div>
            </div>
          </div>
        </el-tab-pane>

        <!-- 探针配置 -->
        <el-tab-pane label="探针配置">
          <div class="probe-tabs-wrapper">
            <div class="probe-list-header">
              <span class="probe-list-title">探针配置</span>
              <el-button
                type="primary"
                size="small"
                plain
                :disabled="store.isRunning || store.isStarting || store.config.probes.length >= store.maxProbes"
                @click="store.addProbe()"
              >
                + 添加皮托管
              </el-button>
              <span class="probe-count-hint">{{ store.config.probes.length }} / {{ store.maxProbes }}</span>
            </div>

            <!-- 共用轴位 -->
            <div class="shared-motion-block">
              <div class="shared-motion-toggle">
                <el-switch v-model="store.config.sharedMotion" size="small" :disabled="store.isRunning" />
                <span class="shared-motion-title">共用轴位</span>
                <span class="shared-motion-desc">勾选后所有探针统一使用下方轴位同步移动；不勾选则各探针独立配置</span>
              </div>
              <div v-if="store.config.sharedMotion" class="channel-block shared-motion-mapping">
                <div class="block-label">全局运动轴映射</div>
                <div class="form-row">
                  <div class="form-group" style="flex:1">
                    <label class="group-label">{{ motionXLabel }} 控制器</label>
                    <el-select v-model="store.config.sharedMotionX.controllerId" placeholder="选择运动控制器" size="small" clearable filterable style="width: 100%">
                      <el-option v-for="mc in motionStore.profiles" :key="mc.id" :label="`${mc.name} (${mc.type})`" :value="mc.id" />
                    </el-select>
                  </div>
                  <div class="form-group">
                    <label class="group-label">{{ motionXAxisLabel }}</label>
                    <el-select v-model="store.config.sharedMotionX.axis" size="small" style="width: 70px">
                      <el-option v-for="axis in getAxisOptions(store.config.sharedMotionX.controllerId)" :key="axis" :label="axis" :value="axis" />
                    </el-select>
                  </div>
                  <div v-if="store.config.layout.pattern !== TraversalPattern.LINE" class="form-group" style="flex:1">
                    <label class="group-label">{{ motionYLabel }} 控制器</label>
                    <el-select v-model="store.config.sharedMotionY.controllerId" placeholder="选择运动控制器" size="small" clearable filterable style="width: 100%">
                      <el-option v-for="mc in motionStore.profiles" :key="mc.id" :label="`${mc.name} (${mc.type})`" :value="mc.id" />
                    </el-select>
                  </div>
                  <div v-if="store.config.layout.pattern !== TraversalPattern.LINE" class="form-group">
                    <label class="group-label">{{ motionYLabel }}轴</label>
                    <el-select v-model="store.config.sharedMotionY.axis" size="small" style="width: 70px">
                      <el-option v-for="axis in getAxisOptions(store.config.sharedMotionY.controllerId)" :key="axis" :label="axis" :value="axis" />
                    </el-select>
                  </div>
                </div>
              </div>
            </div>

            <el-tabs type="card" class="probe-tabs">
              <el-tab-pane
                v-for="probe in store.config.probes"
                :key="probe.probeId"
                :label="probeLabel(probe.probeId)"
              >
                <div class="settings-section probe-config-section">
                  <div class="probe-config-header">
                    <el-switch v-model="probe.enabled" size="small" :disabled="store.isRunning" />
                    <span class="enable-label">启用</span>
                    <el-button
                      size="small"
                      type="danger"
                      plain
                      style="margin-left: auto"
                      :disabled="store.isRunning || store.isStarting || store.config.probes.length <= 1"
                      @click="handleRemoveProbe(probe)"
                    >
                      删除
                    </el-button>
                  </div>

                  <!-- 通道映射 Pt/Ps -->
                  <div class="channel-block">
                    <div class="block-label">通道映射 (Pt/Ps)</div>
                    <el-table :data="probe.probeChannels" size="small" class="channel-table" :header-cell-style="{background:'rgba(255,255,255,0.05)'}">
                      <el-table-column label="通道" width="150" class-name="channel-label-cell">
                        <template #default="{ row }">
                          <span class="channel-label-text">{{ PitotChannelRoleLabels[row.role as PitotChannelRoleValue] || row.role }}</span>
                        </template>
                      </el-table-column>
                      <el-table-column label="采集设备">
                        <template #default="{ row }">
                          <el-select v-model="row.deviceId" placeholder="选择设备" size="small" clearable filterable style="width: 100%">
                            <el-option v-for="dev in deviceStore.profiles" :key="dev.id" :label="`${dev.name} (${dev.type})`" :value="dev.id" />
                          </el-select>
                        </template>
                      </el-table-column>
                      <el-table-column label="通道号" width="100">
                        <template #default="{ row }">
                          <el-select
                            :model-value="row.channel + 1"
                            size="small"
                            style="width:85px"
                            @update:model-value="row.channel = ($event as number) - 1"
                          >
                            <el-option
                              v-for="n in getChannelOptions(row.deviceId)"
                              :key="n"
                              :label="String(n)"
                              :value="n"
                            />
                          </el-select>
                        </template>
                      </el-table-column>
                      <el-table-column label="启用" width="60" align="center">
                        <template #default="{ row }">
                          <el-switch v-model="row.enabled" size="small" />
                        </template>
                      </el-table-column>
                    </el-table>
                    <div class="channel-hint">压力通道按设备配置单位采集并自动换算为 Pa；温度通道自动换算为 ℃</div>
                  </div>

                  <!-- 大气压/气流温度数据源（每探针独立） -->
                  <div class="channel-block">
                    <div class="block-label">大气压/气流温度数据源</div>
                    <div v-for="atm in atmSourceConfigs(probe)" :key="atm.key" class="atm-source-item">
                      <span class="atm-source-name">{{ atm.label }}</span>
                      <el-radio-group v-model="atm.source.mode" size="small" :disabled="store.isRunning" @change="onAtmModeChange(atm)">
                        <el-radio-button :value="ATM_SOURCE_MODE.DEVICE">设备读取</el-radio-button>
                        <el-radio-button :value="ATM_SOURCE_MODE.MANUAL">手动写入</el-radio-button>
                      </el-radio-group>
                      <template v-if="atm.source.mode === ATM_SOURCE_MODE.DEVICE">
                        <el-select v-model="atm.source.deviceId" placeholder="选择采集设备" size="small" clearable filterable style="width: 180px">
                          <el-option v-for="dev in deviceStore.profiles" :key="dev.id" :label="`${dev.name} (${dev.type})`" :value="dev.id" />
                        </el-select>
                        <el-select
                          :model-value="atm.source.channel + 1"
                          size="small"
                          style="width: 80px"
                          :disabled="!atm.source.deviceId"
                          @update:model-value="atm.source.channel = ($event as number) - 1"
                        >
                          <el-option
                            v-for="n in getChannelOptions(atm.source.deviceId)"
                            :key="n"
                            :label="String(n)"
                            :value="n"
                          />
                        </el-select>
                      </template>
                      <el-input-number
                        v-else
                        v-model="atm.source.manualValue"
                        size="small"
                        :step="atm.step"
                        style="width: 140px"
                      />
                      <span v-if="atm.source.mode === ATM_SOURCE_MODE.MANUAL" class="unit-label">{{ atm.unit }}</span>
                    </div>
                  </div>

                  <!-- 运动轴映射 -->
                  <div class="channel-block" :class="{ 'motion-shared': store.config.sharedMotion }">
                    <div class="block-label">
                      运动轴映射
                      <span v-if="store.config.sharedMotion" class="shared-follow-hint">（已跟随全局轴位）</span>
                    </div>
                    <div class="form-row">
                      <div class="form-group" style="flex:1">
                        <label class="group-label">{{ motionXLabel }} 控制器</label>
                        <el-select v-model="probe.motionX.controllerId" placeholder="选择运动控制器" size="small" clearable filterable style="width: 100%" :disabled="store.config.sharedMotion">
                          <el-option v-for="mc in motionStore.profiles" :key="mc.id" :label="`${mc.name} (${mc.type})`" :value="mc.id" />
                        </el-select>
                      </div>
                      <div class="form-group">
                        <label class="group-label">{{ motionXAxisLabel }}</label>
                        <el-select v-model="probe.motionX.axis" size="small" style="width: 70px" :disabled="store.config.sharedMotion">
                          <el-option v-for="axis in getAxisOptions(probe.motionX.controllerId)" :key="axis" :label="axis" :value="axis" />
                        </el-select>
                      </div>
                      <div v-if="store.config.layout.pattern !== TraversalPattern.LINE" class="form-group" style="flex:1">
                        <label class="group-label">{{ motionYLabel }} 控制器</label>
                        <el-select v-model="probe.motionY.controllerId" placeholder="选择运动控制器" size="small" clearable filterable style="width: 100%" :disabled="store.config.sharedMotion">
                          <el-option v-for="mc in motionStore.profiles" :key="mc.id" :label="`${mc.name} (${mc.type})`" :value="mc.id" />
                        </el-select>
                      </div>
                      <div v-if="store.config.layout.pattern !== TraversalPattern.LINE" class="form-group">
                        <label class="group-label">{{ motionYLabel }}轴</label>
                        <el-select v-model="probe.motionY.axis" size="small" style="width: 70px" :disabled="store.config.sharedMotion">
                          <el-option v-for="axis in getAxisOptions(probe.motionY.controllerId)" :key="axis" :label="axis" :value="axis" />
                        </el-select>
                      </div>
                    </div>
                  </div>
                </div>
              </el-tab-pane>
            </el-tabs>
          </div>
        </el-tab-pane>
      </el-tabs>

      <template #footer>
        <el-button type="primary" @click="store.saveConfig(); showSettingsDialog = false">保存</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted, onUnmounted, watch, nextTick } from 'vue'
import { Setting, FolderOpened } from '@element-plus/icons-vue'
import { ConfigService, PitotService } from '@bindings/yx-daq/internal/app'
import { ElMessage, ElMessageBox } from 'element-plus'
import { useDeviceStore } from '../stores/device'
import { useMotionStore } from '../stores/motion'
import { usePitotTestStore } from '../stores/pitotTest'
import type {
  PitotRawData,
  PitotInterpolationResult,
  PitotAtmSource,
  PitotProbeConfig,
} from '../stores/pitotTest/types'
import { ATM_SOURCE_MODE, PITOT_DATA_MODE } from '../stores/pitotTest/types'
import { useAutoSaveConfig } from '../composables/useAutoSaveConfig'
import { useLayoutStepSync } from '../composables/useLayoutStepSync'
import { usePointPreviewCanvas } from '../composables/usePointPreviewCanvas'
import { useTestRealtimeRecording } from '../composables/useTestRealtimeRecording'
import {
  TraversalPattern,
  TraversalPatternLabels,
  PitotChannelRole,
  PitotChannelRoleLabels,
  AxisName,
  type PitotChannelRoleValue,
  type AxisNameValue,
} from '../api/enums'
import { formatDuration, formatSamplingRate, formatSpan } from '../utils/formatDuration'
import { atmSourcePrecision, pitotRolePrecision } from '../utils/writePrecision'
import GlassCard from '../components/GlassCard.vue'
import ValueDisplay from '../components/ValueDisplay.vue'

const store = usePitotTestStore()
const deviceStore = useDeviceStore()
const motionStore = useMotionStore()

// 运动控制可能在独立窗口中改名/增删；返回本窗口时刷新控制器下拉名称
const refreshMotionOnFocus = () => {
  motionStore.fetchProfiles()
  motionStore.fetchStatuses()
}
function refreshMotionOnWindowFocus() {
  window.addEventListener('focus', refreshMotionOnFocus)
}
function stopRefreshMotionOnWindowFocus() {
  window.removeEventListener('focus', refreshMotionOnFocus)
}

function probeLabel(probeId: string): string {
  const match = /^probe(\d+)$/.exec(probeId)
  return match ? `皮托管 ${match[1]}` : probeId
}

// 删除探针：先弹确认；删除后 store 会把剩余探针重新连续编号
async function handleRemoveProbe(probe: PitotProbeConfig) {
  const label = probeLabel(probe.probeId)
  try {
    await ElMessageBox.confirm(
      `将删除「${label}」的通道映射、运动轴与大气数据源配置，删除后剩余探针会重新连续编号。是否继续？`,
      '删除探针确认',
      { confirmButtonText: '删除', cancelButtonText: '取消', type: 'warning' },
    )
  } catch {
    return
  }
  if (store.removeProbe(probe.probeId)) {
    ElMessage.success(`已删除 ${label}`)
  } else {
    ElMessage.error(store.lastError || `删除 ${label} 失败`)
  }
}

// ==================== 实时数据提取 ====================
function getProbeRealtime(probeId: string) {
  return store.realtime?.probeRealtime.find(p => p.probeId === probeId)
}
function getProbeRaw(probeId: string): PitotRawData | undefined {
  return getProbeRealtime(probeId)?.rawData
}
function getProbeInterp(probeId: string): PitotInterpolationResult | undefined {
  return getProbeRealtime(probeId)?.interpResult
}

function getChPrecision(probeId: string, role: PitotChannelRoleValue): number {
  const probe = store.config.probes.find(p => p.probeId === probeId)
  return pitotRolePrecision(deviceStore.profiles, probe, role)
}
function getAtmPrecision(src: PitotAtmSource | undefined): number {
  return atmSourcePrecision(deviceStore.profiles, src)
}
function atmSourceConfigs(probe: PitotProbeConfig) {
  return [
    { key: 'p', label: '大气压 P∞', unit: 'Pa', step: 100, source: probe.pAtmSource },
    { key: 't', label: '气流静温 T∞', unit: '°C', step: 0.1, source: probe.tAtmSource },
  ]
}

// 切到手动写入时给出物理合理默认值，避免默认 0 导致后端校验失败
function onAtmModeChange(atm: { key: string; source: PitotAtmSource }) {
  if (atm.source.mode !== ATM_SOURCE_MODE.MANUAL) return
  if (atm.key === 'p' && atm.source.manualValue <= 0) {
    atm.source.manualValue = 101325
  }
  if (atm.key === 't' && atm.source.manualValue === 0) {
    atm.source.manualValue = 20
  }
}

// 计算模式标识（可压缩 / 不可压缩 / 无效）
function methodText(probeId: string): string {
  const r = getProbeInterp(probeId)
  if (!r) return '等待数据'
  if (!r.valid) return '结果无效'
  return r.compressible ? '可压缩' : '不可压缩'
}
function methodClass(probeId: string): Record<string, boolean> {
  const r = getProbeInterp(probeId)
  return {
    ok: !!r?.valid,
    invalid: !!r && !r.valid,
    compressible: !!r?.valid && r.compressible,
  }
}

function hasProbeResults(probeId: string): boolean {
  return (store.completeProbeDataPoints?.[probeId]?.length ?? 0) > 0
}

const hasAnyResults = computed(() =>
  store.config.probes.some(p => hasProbeResults(p.probeId))
)

async function handleExportAllCSV() {
  const enabledProbes = store.config.probes.filter(p => p.enabled)
  let exported = 0
  for (const probe of enabledProbes) {
    if (hasProbeResults(probe.probeId)) {
      store.exportProbeCSV(probe.probeId)
      exported++
    }
  }
  if (exported === 0) {
    ElMessage.warning('暂无可导出的数据')
  } else {
    ElMessage.success(`已导出 ${exported} 个探针的 CSV 文件`)
  }
}

// ==================== 实时保存 ====================
const { isRecording, handleStartRecording, handleStopRecording } = useTestRealtimeRecording({
  startRecording: () => store.selectAndStartRealtimeRecording(),
  stopRecording: () => store.stopRealtimeRecording(),
})

async function browseSavePath() {
  try {
    const dir = await ConfigService.SelectDataSavePath() as string
    if (dir) {
      store.config.savePath = dir
    }
  } catch (e) {
    console.error('browseSavePath failed:', e)
  }
}

// ==================== 设置弹窗 ====================
const showSettingsDialog = ref(false)

// 通道号枚举选项（1-indexed，仅返回该设备实际启用的通道）
function getChannelOptions(deviceId: string): number[] {
  if (!deviceId) return []
  const profile = deviceStore.profiles.find(p => p.id === deviceId)
  if (!profile) return []
  return profile.channels
    .filter(ch => ch.enabled)
    .map(ch => ch.index + 1)
    .sort((a, b) => a - b)
}

// 探针运动轴标签随布点模式动态变化
const motionXLabel = computed(() => {
  switch (store.config.layout.pattern) {
    case TraversalPattern.LINE: return '移动轴'
    case TraversalPattern.FAN: return 'R 方向'
    default: return 'X 方向'
  }
})
const motionYLabel = computed(() => {
  switch (store.config.layout.pattern) {
    case TraversalPattern.FAN: return 'θ 方向'
    default: return 'Y 方向'
  }
})
const motionXAxisLabel = computed(() => {
  const label = motionXLabel.value
  return label.endsWith('轴') ? label : label + '轴'
})

function getAxisOptions(controllerId: string): AxisNameValue[] {
  if (!controllerId) return [AxisName.X, AxisName.Y]
  const profile = motionStore.profiles.find(p => p.id === controllerId)
  if (profile?.axes?.length) {
    const axes = profile.axes.filter(a => a.enabled).map(a => a.name as AxisNameValue)
    return axes.length > 0 ? axes : [AxisName.X, AxisName.Y]
  }
  return [AxisName.X, AxisName.Y]
}

const phaseLabel = computed(() => {
  const map: Record<string, string> = {
    starting: '启动中',
    moving: '移动中',
    waiting: '稳定中',
    acquiring: '采集中',
    completed: '完成',
    acquired: '已采集',
  }
  return map[store.progress?.phase || ''] || '采集中'
})

// 步长快捷设置（同步到矩形 xSteps/ySteps 分段）
const { rectXStep, rectYStep } = useLayoutStepSync(
  computed(() => store.config.layout),
)

// 扇形步长快捷设置（同步到 fan.rSteps/thetaSteps 分段）
const fanRStep = ref(5)
const fanThetaStep = ref(15)
watch(
  () => {
    const fan = store.config.layout.fan
    if (!fan) return null
    return {
      rStart: fan.rSteps[0]?.start ?? 0,
      rEnd: fan.rSteps[0]?.end ?? 0,
      thetaStart: fan.thetaSteps[0]?.start ?? 0,
      thetaEnd: fan.thetaSteps[0]?.end ?? 0,
      rStep: fanRStep.value,
      thetaStep: fanThetaStep.value,
    }
  },
  (val, oldVal) => {
    if (!val) return
    const keys = ['rStart', 'rEnd', 'thetaStart', 'thetaEnd', 'rStep', 'thetaStep'] as const
    if (oldVal && keys.every(k => val[k] === oldVal[k])) return
    const fan = store.config.layout.fan
    if (!fan) return
    fan.rSteps = [{ start: val.rStart, end: val.rEnd, step: val.rStep }]
    fan.thetaSteps = [{ start: val.thetaStart, end: val.thetaEnd, step: val.thetaStep }]
  },
  { immediate: true, deep: true },
)

// 自定义点编辑器
const customPoints = computed({
  get: () => store.config.layout.customPoints ?? [],
  set: (val) => { store.config.layout.customPoints = val },
})

function addCustomPoint() {
  if (!store.config.layout.customPoints) store.config.layout.customPoints = []
  store.config.layout.customPoints.push({ id: `pt-${Date.now()}`, x: 0, y: 0 })
}
function removeCustomPoint(index: number) {
  if (!store.config.layout.customPoints) return
  store.config.layout.customPoints.splice(index, 1)
}

// ==================== 布点预览 Canvas ====================
const { pointCanvasRef, previewPoints, drawPointCanvas } = usePointPreviewCanvas({
  layout: computed(() => store.config.layout),
  progress: computed(() => store.progress),
  isRunning: computed(() => store.isRunning),
  canvasSize: 'parent',
  padding: { left: 52, right: 16, top: 12, bottom: 36 },
  pointRadiusFactor: 120,
  supportCustomPattern: true,
})

const completedPoints = computed(() => store.progress?.completedPoints ?? 0)
const progressPercentage = computed(() => {
  const total = previewPoints.value.length
  if (total === 0) return 0
  return ((completedPoints.value / total) * 100).toFixed(1)
})

// ==================== 耗时预估 vs 实际 ====================
const timingInfo = computed(() => store.timing)
const timingTotalPoints = computed(() => previewPoints.value.length)

const timingAvgPerPointMs = computed(() => {
  const t = timingInfo.value
  if (!t) return 0
  if (t.actualPoints > 0 && store.liveElapsedMs > 0) return store.liveElapsedMs / t.actualPoints
  return t.estimatedTotalMs / Math.max(1, timingTotalPoints.value)
})

const timingRemainingMs = computed(() => {
  if (!timingInfo.value) return 0
  const remaining = Math.max(0, timingTotalPoints.value - completedPoints.value)
  if (remaining === 0) return 0
  return remaining * timingAvgPerPointMs.value
})

const timingOverrun = computed(() => {
  const t = timingInfo.value
  if (!t || completedPoints.value <= 0) return false
  const expected = (t.estimatedTotalMs / Math.max(1, timingTotalPoints.value)) * completedPoints.value
  return expected > 0 && store.liveElapsedMs > expected * 1.2
})

const timingRemainingText = computed(() => {
  if (!timingInfo.value) return '--'
  if (timingRemainingMs.value > 0) return formatDuration(timingRemainingMs.value)
  if (timingTotalPoints.value > 0 && completedPoints.value >= timingTotalPoints.value) return '已完成'
  return '--'
})

watch(
  [previewPoints, pointCanvasRef, () => store.config.layout],
  () => {
    nextTick(drawPointCanvas)
  },
  { deep: true }
)

// 直线模式固定坐标恒为 0
watch(
  () => store.config.layout.pattern,
  (pattern) => {
    if (pattern === TraversalPattern.LINE && store.config.layout.line) {
      store.config.layout.line.fixed = 0
    }
  },
)

// ==================== 生命周期 ====================
const { markInitialized } = useAutoSaveConfig({
  config: computed(() => store.config),
  isRunning: computed(() => store.isRunning),
  saveConfig: () => store.saveConfig(),
  stopRealtimeMonitor: () => store.stopRealtimeMonitor(),
  startRealtimeMonitor: () => store.startRealtimeMonitor(),
})

let canvasResizeObserver: ResizeObserver | null = null
let viewDisposed = false

onMounted(async () => {
  store.startListening()
  await store.loadConfig()
  markInitialized()
  await store.startRealtimeMonitor()
  deviceStore.fetchProfiles()
  deviceStore.fetchStatuses()
  motionStore.fetchProfiles()
  motionStore.fetchStatuses()
  nextTick(drawPointCanvas)
  try {
    isRecording.value = await PitotService.IsPitotRealtimeRecording()
  } catch (e) {
    console.warn('IsPitotRealtimeRecording failed:', e)
  }
  if (!viewDisposed) refreshMotionOnWindowFocus()
  const canvas = pointCanvasRef.value
  if (canvas?.parentElement) {
    canvasResizeObserver = new ResizeObserver(() => { nextTick(drawPointCanvas) })
    canvasResizeObserver.observe(canvas.parentElement)
  }
})

onUnmounted(() => {
  viewDisposed = true
  stopRefreshMotionOnWindowFocus()
  store.stopListening()
  store.stopRealtimeMonitor()
  if (canvasResizeObserver) {
    canvasResizeObserver.disconnect()
    canvasResizeObserver = null
  }
})
</script>

<style lang="scss" scoped>
.pitot-test-view {
  display: flex;
  flex-direction: column;
  gap: 8px;
  height: 100%;
  min-height: 0;
}

.toolbar {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 8px 12px;
  background: rgba(255,255,255,0.04);
  border-radius: 8px;
  border: 1px solid rgba(255,255,255,0.08);
  gap: 12px;
}

.toolbar-left, .toolbar-right {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-shrink: 0;
}

.toolbar-progress {
  flex: 1;
  max-width: 420px;
  background: rgba(0, 0, 0, 0.2);
  border: 1px solid rgba(255,255,255,0.06);
  border-radius: 6px;
  padding: 6px 10px;
  display: flex;
  flex-direction: column;
  gap: 3px;
}

.toolbar-progress :deep(.el-progress-bar__outer) {
  border-radius: 3px;
  background-color: rgba(255,255,255,0.06) !important;
}

.toolbar-progress :deep(.el-progress__text) {
  font-size: 11px;
  color: #fff;
  min-width: 32px;
}

.probe-count { font-size: 12px; color: #00ff88; }

.status-text {
  font-size: 12px;
  color: rgba(255,255,255,0.65);
  padding: 2px 8px;
  background: rgba(0,0,0,0.2);
  border-radius: 4px;
}

.error-bar { margin: 0; }

.test-progress-meta {
  display: flex;
  justify-content: space-between;
  align-items: center;
  font-size: 11px;
  color: rgba(255,255,255,0.5);
}

.test-progress-meta .meta-item {
  display: flex;
  align-items: center;
  gap: 4px;
}

.phase-badge {
  padding: 1px 6px;
  border-radius: 3px;
  font-size: 10px;
  font-weight: 600;
  color: #fff;
}
.phase-badge.moving   { background: rgba(255,170,0,0.35); color: #ffcc66; }
.phase-badge.waiting  { background: rgba(255,51,102,0.35); color: #ff7799; }
.phase-badge.acquiring{ background: rgba(0,245,255,0.25); color: #66f5ff; }

.main-content {
  display: grid;
  grid-template-columns: 5fr 7fr;
  grid-template-rows: 1fr;
  gap: 16px;
  align-items: stretch;
  flex: 1;
  min-height: 0;

  @media (max-width: 1200px) {
    grid-template-columns: 1fr;
  }
}

// ==================== 左侧：布点预览与控制 ====================
.preview-section {
  display: flex;
  flex-direction: column;
  align-self: stretch;

  :deep(.glass-card) {
    display: flex;
    flex-direction: column;
    height: 100%;
  }
  :deep(.card-body) {
    display: flex;
    flex-direction: column;
    flex: 1;
    min-height: 0;
  }
}

.grid-hint {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  font-size: 11px;
  color: rgba(255,255,255,0.5);
}

.pulse-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: $color-info;
  box-shadow: 0 0 4px $color-info-glow;
  animation: pulse-fade 1.5s ease-in-out infinite;
}

@keyframes pulse-fade {
  0%, 100% { opacity: 1; }
  50% { opacity: 0.3; }
}

.point-legend {
  display: grid;
  grid-template-columns: repeat(5, 1fr);
  gap: 6px;
  margin-bottom: 10px;
  padding: 8px;
  background: rgba(0,0,0,0.25);
  border-radius: 8px;
  border: 1px solid rgba(255,255,255,0.06);
}

.legend-item {
  display: flex;
  align-items: center;
  gap: 4px;
  justify-content: center;
  font-size: 10px;
  color: rgba(255,255,255,0.55);
}

.legend-dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  display: inline-block;

  &.pending { background: rgba(255,255,255,0.35); border: 1px solid rgba(255,255,255,0.2); }
  &.moving { background: #ffaa00; box-shadow: 0 0 4px rgba(255,170,0,0.6); }
  &.acquiring { background: #00f5ff; box-shadow: 0 0 4px rgba(0,245,255,0.6); }
  &.waiting { background: #ff3366; box-shadow: 0 0 4px rgba(255,51,102,0.6); }
  &.completed { background: #00ff88; box-shadow: 0 0 4px rgba(0,255,136,0.5); }
}

.canvas-wrapper {
  position: relative;
  width: 100%;
  flex: 1;
  min-height: 0;
  background: #050810;
  border-radius: 8px;
  border: 1px solid rgba(255,255,255,0.08);
  padding: 10px;
  display: flex;
  align-items: center;
  justify-content: center;
  overflow: hidden;
}

.point-canvas {
  display: block;
  margin: 0 auto;
  border-radius: 6px;
  background: transparent;
  max-width: 100%;
}

.point-count-warning {
  position: absolute;
  bottom: 12px;
  left: 50%;
  transform: translateX(-50%);
  font-size: 11px;
  color: #ff9800;
  text-align: center;
  background: rgba(0,0,0,0.7);
  padding: 3px 10px;
  border-radius: 4px;
}

// 进度看板
.progress-dashboard {
  margin-top: 12px;
  background: rgba(0,0,0,0.3);
  border: 1px solid rgba(255,255,255,0.08);
  padding: 12px;
  border-radius: 8px;
  display: flex;
  flex-direction: column;
  gap: 6px;
  font-size: 11px;
}

.progress-row {
  display: flex;
  justify-content: space-between;
  align-items: center;
}

.progress-label {
  color: rgba(255,255,255,0.5);
}

.progress-value {
  font-weight: 600;
  color: rgba(255,255,255,0.85);

  &.accent { color: #00ff88; }
  &.overrun { color: #ffaa00; }
}

.timing-rows {
  margin-top: 4px;
  padding-top: 8px;
  border-top: 1px dashed rgba(255,255,255,0.12);
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.timing-sub {
  font-size: 10px;
  line-height: 1.45;
  color: rgba(255,255,255,0.4);
  font-family: 'JetBrains Mono', 'Fira Code', Consolas, monospace;
  font-variant-numeric: tabular-nums;
}

.mono-num {
  font-family: 'JetBrains Mono', 'Fira Code', Consolas, monospace;
  font-variant-numeric: tabular-nums;
}

.progress-bar-track {
  width: 100%;
  height: 6px;
  background: rgba(255,255,255,0.08);
  border-radius: 3px;
  overflow: hidden;
}

.progress-bar-fill {
  height: 100%;
  background: linear-gradient(90deg, #00ff88, #66ffaa);
  border-radius: 3px;
  transition: width 0.3s ease;
  box-shadow: 0 0 8px rgba(0,255,136,0.5);
}

// ==================== 右侧：探针卡片堆叠 ====================
.probes-stack {
  display: flex;
  flex-direction: column;
  gap: 8px;
  height: 100%;
  min-height: 0;
  overflow-y: auto;
}

.probe-card-wrapper {
  flex: 1 0 auto;
  min-height: fit-content;

  :deep(.glass-card) {
    padding: 10px 12px;
    height: 100%;
    display: flex;
    flex-direction: column;
  }
  :deep(.card-header) {
    margin-bottom: 6px;
    padding-bottom: 4px;
    flex-shrink: 0;
  }
  :deep(.card-body) {
    flex: 1;
    min-height: 0;
    display: flex;
    flex-direction: column;
  }
  :deep(.card-title) {
    font-size: 13px;
  }
  :deep(.card-icon) {
    font-size: 16px;
  }

  &.disabled {
    opacity: 0.5;
  }
}

.method-indicator {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 2px 10px;
  border-radius: 12px;
  font-size: 11px;
  background: rgba(255,255,255,0.06);
  color: rgba(255,255,255,0.45);
  border: 1px solid rgba(255,255,255,0.08);
  margin-right: 6px;

  &.ok {
    background: rgba(0,255,136,0.1);
    color: #00ff88;
    border-color: rgba(0,255,136,0.2);
  }
  &.compressible {
    background: rgba(255,170,0,0.12);
    color: #ffcc66;
    border-color: rgba(255,170,0,0.25);
  }
  &.invalid {
    background: rgba(255,51,102,0.12);
    color: #ff7799;
    border-color: rgba(255,51,102,0.25);
  }
}

.method-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: rgba(255,255,255,0.3);
  flex-shrink: 0;

  .method-indicator.ok & { background: #00ff88; box-shadow: 0 0 6px rgba(0,255,136,0.6); }
  .method-indicator.compressible & { background: #ffaa00; box-shadow: 0 0 6px rgba(255,170,0,0.6); }
  .method-indicator.invalid & { background: #ff3366; box-shadow: 0 0 6px rgba(255,51,102,0.6); }
}

.method-text {
  white-space: nowrap;
}

.section-label {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 10px;
  color: rgba(255,255,255,0.5);
  font-weight: 500;
  margin-bottom: 4px;
}

.label-dot {
  width: 5px;
  height: 5px;
  border-radius: 50%;
  display: inline-block;
  flex-shrink: 0;

  &.indigo { background: #6366f1; box-shadow: 0 0 4px rgba(99,102,241,0.6); }
  &.emerald { background: #00ff88; box-shadow: 0 0 4px rgba(0,255,136,0.6); }
  &.cyan { background: #00f5ff; box-shadow: 0 0 4px rgba(0,245,255,0.6); }
  &.magenta { background: #b829ff; box-shadow: 0 0 4px rgba(184,41,255,0.6); }
  &.green { background: #00ff88; box-shadow: 0 0 4px rgba(0,255,136,0.6); }
  &.red { background: #ff6b6b; box-shadow: 0 0 4px rgba(255,107,107,0.6); }
  &.orange { background: #ffaa00; box-shadow: 0 0 4px rgba(255,170,0,0.6); }
  &.teal { background: $color-info; box-shadow: 0 0 4px rgba(0, 170, 255, 0.6); }
}

.raw-section {
  margin-bottom: 10px;
}

.raw-grid {
  display: grid;
  grid-template-columns: repeat(4, 1fr);
  gap: 6px;

  @media (max-width: 900px) {
    grid-template-columns: repeat(2, 1fr);
  }
}

.raw-cell {
  background: rgba(0,0,0,0.35);
  border: 1px solid rgba(255,255,255,0.06);
  padding: 8px 4px;
  border-radius: 8px;
  text-align: center;
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 3px;
  transition: background 0.2s, border-color 0.2s;

  &:hover {
    background: rgba(0,0,0,0.55);
    border-color: rgba(255,255,255,0.12);
  }
}

.raw-cell .cell-label {
  font-size: 11px;
  color: rgba(255,255,255,0.5);
  font-weight: 600;
  margin-bottom: 2px;
}

.raw-cell :deep(.value-display),
.interp-cell :deep(.value-display) {
  .value {
    font-size: 16px;
  }
  .unit {
    font-size: 11px;
  }
}

.interp-grid {
  display: grid;
  grid-template-columns: repeat(4, 1fr);
  gap: 6px;

  @media (max-width: 1100px) {
    grid-template-columns: repeat(2, 1fr);
  }
}

.interp-cell {
  background: rgba(0,0,0,0.25);
  border: 1px solid rgba(255,255,255,0.05);
  padding: 8px 6px;
  border-radius: 8px;
  display: flex;
  flex-direction: column;
  gap: 4px;
  transition: background 0.2s, border-color 0.2s;

  &:hover {
    background: rgba(0,0,0,0.5);
    border-color: rgba(255,255,255,0.12);
  }
}

.interp-label {
  display: flex;
  align-items: center;
  gap: 5px;
  font-size: 11px;
  color: rgba(255,255,255,0.5);
}

.interp-error {
  margin-top: 6px;
  font-size: 11px;
  color: #ff7799;
}

// ==================== 设置弹窗 ====================
.settings-section {
  margin-bottom: 16px;
  padding: 12px;
  background: rgba(255,255,255,0.03);
  border-radius: 8px;
  border: 1px solid rgba(255,255,255,0.06);
}

.section-title {
  font-size: 12px;
  font-weight: 600;
  color: rgba(255,255,255,0.85);
  margin-bottom: 12px;
  padding-bottom: 8px;
  border-bottom: 1px solid rgba(255,255,255,0.08);
}

.form-row {
  display: flex;
  gap: 20px;
  margin-bottom: 12px;
  flex-wrap: wrap;
  &:last-child { margin-bottom: 0; }
}

.form-group {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.group-label {
  font-size: 11px;
  color: rgba(255,255,255,0.55);
  font-weight: 500;
}

.browse-save-btn {
  width: 36px;
  padding: 0;
  background: rgba(255,255,255,0.1);
  border-color: rgba(255,255,255,0.18);
  color: rgba(255,255,255,0.9);
  font-size: 16px;
  &:hover,
  &:focus {
    background: rgba(255,255,255,0.2);
    border-color: rgba(255,255,255,0.35);
    color: #fff;
  }
  &:active {
    background: rgba(255,255,255,0.28);
  }
  :deep(.el-icon) {
    font-size: 16px;
  }
}

.range-inputs, .point-inputs {
  display: flex;
  align-items: center;
  gap: 6px;
}

.range-separator {
  color: rgba(255,255,255,0.4);
  font-size: 12px;
}

.unit-label {
  font-size: 11px;
  color: rgba(255,255,255,0.4);
  margin-left: 4px;
}

.compact-form :deep(.el-form-item) {
  margin-bottom: 10px;
}

.custom-points-editor {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.custom-point-row {
  display: flex;
  align-items: center;
  gap: 8px;
}

.cp-index {
  font-size: 11px;
  color: rgba(255,255,255,0.45);
  width: 24px;
  text-align: right;
}

.probe-config-section {
  border-left: 3px solid rgba(0,245,255,0.3);
}

.probe-config-header {
  display: flex;
  align-items: center;
  gap: 10px;
  margin-bottom: 10px;

  .enable-label {
    font-size: 12px;
    color: rgba(255,255,255,0.7);
  }
}

.probe-tabs-wrapper {
  overflow-x: auto;
  margin-top: 10px;
}

.shared-motion-block {
  margin-bottom: 10px;
}

.shared-motion-toggle {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 6px 10px;
  background: rgba($color-accent, 0.06);
  border: 1px solid rgba($color-accent, 0.15);
  border-radius: 4px;

  .shared-motion-title {
    font-size: 12px;
    font-weight: 600;
    color: $text-primary;
  }

  .shared-motion-desc {
    font-size: 11px;
    color: $text-muted;
  }
}

.shared-motion-mapping {
  margin-top: 8px;
}

.shared-follow-hint {
  font-size: 11px;
  font-weight: 400;
  color: rgba($color-accent, 0.7);
}

.probe-list-header {
  display: flex;
  align-items: center;
  gap: 10px;
  margin-bottom: 8px;

  .probe-list-title {
    font-size: 13px;
    font-weight: 500;
    color: rgba(255, 255, 255, 0.85);
  }
}

.probe-count-hint {
  font-size: 12px;
  color: rgba(255, 255, 255, 0.55);
  font-family: 'JetBrains Mono', monospace;
  margin-left: auto;
}

.probe-tabs {
  :deep(.el-tabs__header) {
    margin-bottom: 10px;
    border-bottom: 1px solid rgba(255,255,255,0.1);
  }
  :deep(.el-tabs__nav) {
    border: none !important;
    display: inline-flex !important;
    width: auto !important;
  }
  :deep(.el-tabs__item) {
    font-size: 12px;
    color: rgba(255,255,255,0.85);
    background: rgba(255,255,255,0.04);
    border: 1px solid rgba(255,255,255,0.08) !important;
    border-radius: 4px 4px 0 0;
    margin-right: 4px;
    padding: 0 14px !important;
    height: 28px !important;
    line-height: 26px !important;
    flex: 0 0 auto !important;
    transition: all 0.2s ease;
    &.is-active {
      color: #00f5ff;
      font-weight: 600;
      background: rgba(0,245,255,0.12);
      border-color: rgba(0,245,255,0.5) !important;
      border-bottom-color: transparent !important;
      box-shadow: 0 -2px 8px rgba(0,245,255,0.2);
    }
    &:hover:not(.is-active) {
      color: #ffffff;
      background: rgba(255,255,255,0.08);
    }
  }
  :deep(.el-tabs__nav-wrap::after) {
    background-color: transparent;
  }
}

.atm-source-item {
  display: flex;
  align-items: center;
  gap: $spacing-sm;
  margin-bottom: $spacing-sm;
  flex-wrap: wrap;

  &:last-child { margin-bottom: 0; }
}
.atm-source-name {
  font-size: $font-size-sm;
  color: $text-tertiary;
  width: 96px;
  flex-shrink: 0;
}

.channel-block {
  margin-top: 10px;
}

.block-label {
  font-size: 11px;
  color: rgba(255,255,255,0.5);
  margin-bottom: 6px;
}

.channel-table {
  :deep(th) {
    font-size: 11px;
    color: rgba(255,255,255,0.7) !important;
    font-weight: 600;
    padding: 6px 4px !important;
  }
  :deep(td) {
    font-size: 11px;
    color: rgba(255,255,255,0.6);
    padding: 4px 4px !important;
  }
  :deep(.channel-label-cell) {
    .cell {
      white-space: nowrap;
    }
  }
}

.channel-label-text {
  white-space: nowrap;
}

.channel-hint {
  margin-top: 6px;
  font-size: 11px;
  color: rgba(255,255,255,0.4);
}

// 弹窗 append-to-body，scoped 选择器无法命中；用 :global 限定到本视图专属 class
:global(.pitot-settings-dialog) {
  .el-tabs__nav-wrap::after {
    background: rgba(255,255,255,0.08);
  }
  .el-tabs__item {
    font-size: 13px;
    color: rgba(255,255,255,0.85);
    font-weight: 500;
    &:hover:not(.is-active) {
      color: #ffffff;
    }
    &.is-active {
      color: #00f5ff;
      font-weight: 600;
    }
  }
  .el-tabs__active-bar {
    background: #00f5ff;
  }

  .probe-tabs .el-tabs__item {
    font-size: 12px;
    color: rgba(255,255,255,0.8);
    &:hover:not(.is-active) {
      color: rgba(255,255,255,0.95);
    }
    &.is-active {
      color: #00f5ff;
      font-weight: 600;
    }
  }
}
</style>
