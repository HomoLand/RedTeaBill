export const zhCommon = {
  // Brand & Document
  brand: '红茶账单',
  brandSub: '个人账单与订阅管家',
  docTitle: 'RedTeaBill · 红茶账单',

  // Navigation
  navDashboard: '总览大屏',
  navSubscriptions: '订阅与账单',
  navCalendar: '续费日历',
  navInfra: '用量与资源',
  navSettings: '系统设置',

  // Shared Actions & States
  syncAll: '同步全部',
  syncing: '同步中...',
  logout: '退出登录',
  baseCurrency: '基准币种',
  monthlyBudget: '月度预算',
  save: '保存',
  cancel: '取消',
  confirm: '确认',
  delete: '删除',
  edit: '编辑',
  create: '新建',
  loading: '加载中...',
  noData: '暂无数据',
  testConn: '测试连接',
  testing: '测试中...',
  renew: '立即续费',
  renewing: '处理中...',
  enabled: '已启用',
  disabled: '已停用',

  // Categories
  catAll: '全部',
  cat_vps: 'VPS',
  cat_domain: '域名',
  cat_cloud_fixed: '云固定套餐',
  cat_ai_member: 'AI 会员',
  cat_telecom: '运营商/宽带',
  cat_saas: 'SaaS',
  cat_media: '影音媒体',
  cat_hardware: '硬件摊销',
  cat_cloud_usage: '云按量账单',
  cat_electricity: '机房电费',
  cat_other: '其他',

  // Billing Cycles
  cyc_monthly: '月付',
  cyc_quarterly: '季付',
  cyc_semiannual: '半年付',
  cyc_annual: '年付',
  cyc_biennial: '两年付',
  cyc_triennial: '三年付',
  cyc_custom: '自定义月数',

  // Dashboard Shared
  annualEst: '年化',
  daysLeft: '天后',
  overdueDays: '已逾期',
  dueToday: '今日到期',
  chartTrend: '近 12 个月历史支出趋势',

  // Subscriptions Shared
  addSub: '新增订阅 / 资产',
  llmEntry: 'AI 智能录入',
  importBtn: '导入',
  backupBtn: '下载备份',
  quickTemplates: '快捷模板',

  // Sources Shared
  connectSource: '接入云厂 / 平台',
  manualSync: '手动同步',

  // Usage & Quotas Tabs
  tabCloud: '公有云账号',
  tabDomains: '域名与 RDAP',
  tabAI: '模型额度',
  tabPower: '机房电费',
  tabVPS: 'VPS 月流量',

  // Auth Existing Keys
  setupTitle: '初始化红茶账单',
  setupDesc: '创建本地管理员账号，所有云厂密钥均采用 AES-256-GCM 加密落盘。',
  loginTitle: '登录红茶账单',
  username: '用户名',
  password: '密码',
  loginBtn: '登录',
  setupBtn: '初始化并进入',
  ssoLogin: '使用 SSO 单点登录',

  // Currency
  'currency.rtbUnit': '瓶红茶',
  'currency.rtbOption': 'RTB · 红茶',

  // Vendors
  'vendor.aliyun': '阿里云',
  'vendor.tencent': '腾讯云',
  'vendor.huawei': '华为云',
  'vendor.ctyun': '天翼云',
  'vendor.aws': 'AWS',
  'vendor.gcp': 'Google Cloud',
  'vendor.azure': 'Azure',
  'vendor.cloudflare': 'Cloudflare',
  'vendor.digitalocean': 'DigitalOcean',
  'vendor.vultr': 'Vultr',
  'vendor.linode': 'Linode',
  'vendor.hetzner': 'Hetzner',
  'vendor.virtfusion': 'VirtFusion',
  'vendor.virtualizor': 'Virtualizor',
  'vendor.spaceship': 'Spaceship',
  'vendor.dynadot': 'Dynadot',
  'vendor.sav': 'Sav',
  'vendor.rdap': 'RDAP',
  'vendor.openai': 'OpenAI',
  'vendor.openrouter': 'OpenRouter',
  'vendor.deepseek': 'DeepSeek',
  'vendor.siliconflow': '硅基流动',
  'vendor.moonshot': 'Moonshot',
  'vendor.custom_ai': '自定义模型',
  'vendor.prometheus': 'Prometheus',
  'vendor.homelabPower': '机房电费',

  // Common UI
  'common.syncFinished': '同步完成：成功 {ok}，失败 {err}',
  'common.syncFailed': '同步失败',
  'common.dismissNotification': '关闭提示',
  'common.all': '全部',
  'common.reset': '重置',
  'common.copy': '复制',
  'common.retry': '重试',

  // Layout
  'layout.expandSidebar': '展开导航栏',
  'layout.collapseSidebar': '收起导航栏',
  'layout.expandNavAria': '展开导航栏',
  'layout.collapseNavAria': '收起导航栏',
  'layout.switchLangTitle': 'Switch to English',
  'layout.lightModeTitle': '切换浅色主题',
  'layout.darkModeTitle': '切换深色主题',

  // Auth Extended
  'auth.usernamePlaceholder': '输入用户名',
  'auth.passwordPlaceholderSetup': '至少 6 位字符',
  'auth.passwordPlaceholderLogin': '输入密码',
  'auth.errUsernameRequired': '请输入用户名',
  'auth.errPasswordMin': '管理员密码至少需要 6 位字符',
  'auth.errFailed': '认证失败，请检查账号或密码',
  'auth.errTitle': '验证未通过',
  'auth.ssoNotAllowed': '该 SSO 账号尚未在此平台登记，请联系管理员在「安全与接口 → 用户管理」中预建账号。',
  'auth.userDisabled': '该账号已被管理员停用，无法登录。',
  'auth.ssoFailed': 'SSO 登录失败，请重试或联系管理员检查身份源配置。',
  'auth.footerBrand': 'RedTeaBill · 红茶账单',

  // Image Attachment Errors
  'image.readDataFailed': '读取图片数据失败',
  'image.readFileFailed': '读取图片文件失败',
  'image.invalidDataUrl': '图片数据格式无效',
  'image.decodeFailed': '图片解码失败',
  'image.unsupportedType': '不支持的图片格式（{mime}），仅支持 PNG、JPEG、WebP、GIF。',
  'image.unknownType': '未知',
  'image.canvasUnavailable': '浏览器不支持 Canvas 2D 压缩',
  'image.emptyPayload': '图片内容为空',
} as const

export const zhCommonLists = {
  'layout.sipQuotes': [
    '（递上一杯冰红茶）看账单别太焦虑，先喝口茶缓一缓',
    '这杯红茶有点昏睡效果，但云账单会让你瞬间清醒',
    '114514？放心，这个月的账单还没到那个数',
    '红茶可以续杯，按量实例忘记关可就真扣钱了',
    '压力马斯内！先喝一口冰红茶压压惊',
    '运维的快乐很简单：账单没暴涨，冰箱里还有冰红茶',
    '小声提醒：再点几下账单也不会自动打折哦',
    '喝口红茶休息一下，顺便检查有没有吃灰的订阅',
  ],
  'layout.deepSipQuotes': [
    '24岁，是运维，正在核对本月的云账单...',
    '隐藏成就解锁：连点红茶杯（预算 +0，心情 +114）',
    '好时代来临力！（指本月终于没忘关测试机器）',
    '杯子都被你点烫了，不如去看看有没有能省下几瓶红茶的闲置订阅',
    '哼哼啊啊啊！再点下去红茶要溢出到 Prometheus 了',
    '已进入深度喝茶模式：续费日历暂时眼不见为净 5 秒',
  ],
  'auth.loginSubtitles': [
    '口渴了，来看看这个月买了多少瓶红茶',
    '茶凉之前，先对一遍本月的云账单',
    '今天也是数着红茶瓶数过日子的运维',
    '看看本月预算还够买几箱冰红茶',
    '喝杯红茶压压惊，再打开本月账单',
    '先干了这杯红茶，再面对续费日历',
  ],
  'auth.footerQuotes': [
    '压力马斯内 · 数据本地加密存储',
    '冰红茶常备 · 密钥本地 AES-256-GCM 加密',
    '预算有数 · 续费提前提醒不翻车',
    '好喝又好算 · 零外部数据上报',
  ],
} as const
