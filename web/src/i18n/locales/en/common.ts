import type { zhCommon, zhCommonLists } from '../zh/common'

export const enCommon: Record<keyof typeof zhCommon, string> = {
  // Brand & Document
  brand: 'RedTeaBill',
  brandSub: 'Bills, Cloud & Subscriptions',
  docTitle: 'RedTeaBill',

  // Navigation
  navDashboard: 'Overview',
  navSubscriptions: 'Subs & Bills',
  navCalendar: 'Calendar',
  navInfra: 'Usage & Quotas',
  navSettings: 'Settings',

  // Shared Actions & States
  syncAll: 'Sync All',
  syncing: 'Syncing...',
  logout: 'Sign Out',
  baseCurrency: 'Base Currency',
  monthlyBudget: 'Monthly Budget',
  save: 'Save',
  cancel: 'Cancel',
  confirm: 'Confirm',
  delete: 'Delete',
  edit: 'Edit',
  create: 'Create',
  loading: 'Loading...',
  noData: 'No data yet',
  testConn: 'Test Connection',
  testing: 'Testing...',
  renew: 'Renew',
  renewing: 'Renewing...',
  enabled: 'Enabled',
  disabled: 'Disabled',

  // Categories
  catAll: 'All',
  cat_vps: 'VPS',
  cat_domain: 'Domain',
  cat_cloud_fixed: 'Cloud Fixed',
  cat_ai_member: 'AI Plan',
  cat_telecom: 'Telecom/ISP',
  cat_saas: 'SaaS',
  cat_media: 'Media',
  cat_hardware: 'Hardware',
  cat_cloud_usage: 'Cloud Usage',
  cat_electricity: 'Electricity',
  cat_other: 'Other',

  // Billing Cycles
  cyc_monthly: 'Monthly',
  cyc_quarterly: 'Quarterly',
  cyc_semiannual: 'Semiannual',
  cyc_annual: 'Annual',
  cyc_biennial: 'Biennial',
  cyc_triennial: 'Triennial',
  cyc_custom: 'Custom',

  // Dashboard Shared
  annualEst: 'Annual',
  daysLeft: 'd left',
  overdueDays: 'overdue',
  dueToday: 'Due today',
  chartTrend: '12-Month Spend Trend',

  // Subscriptions Shared
  addSub: 'Add Asset / Sub',
  llmEntry: 'Smart Entry',
  importBtn: 'Import',
  backupBtn: 'Backup',
  quickTemplates: 'Templates',

  // Sources Shared
  connectSource: 'Connect Cloud / Platform',
  manualSync: 'Sync Now',

  // Usage & Quotas Tabs
  tabCloud: 'Cloud Accounts',
  tabDomains: 'Domains & RDAP',
  tabAI: 'Model Credits',
  tabPower: 'Electricity',
  tabVPS: 'VPS Usage',

  // Auth Existing Keys
  setupTitle: 'Set up RedTeaBill',
  setupDesc: 'Create your administrator account. All credentials are stored with AES-256-GCM encryption.',
  loginTitle: 'Sign in to RedTeaBill',
  username: 'Username',
  password: 'Password',
  loginBtn: 'Sign In',
  setupBtn: 'Initialize & Launch',
  ssoLogin: 'Sign in with SSO',

  // Currency
  'currency.rtbUnit': 'RTB',
  'currency.rtbOption': 'RTB · RedTea',

  // Vendors
  'vendor.aliyun': 'Alibaba Cloud',
  'vendor.tencent': 'Tencent Cloud',
  'vendor.huawei': 'Huawei Cloud',
  'vendor.ctyun': 'CTYun',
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
  'vendor.siliconflow': 'SiliconFlow',
  'vendor.moonshot': 'Moonshot',
  'vendor.custom_ai': 'Custom AI',
  'vendor.prometheus': 'Prometheus',
  'vendor.homelabPower': 'Homelab Power',

  // Common UI
  'common.syncFinished': 'Sync finished: {ok} ok, {err} failed',
  'common.syncFailed': 'Sync failed',
  'common.dismissNotification': 'Dismiss notification',
  'common.all': 'All',
  'common.reset': 'Reset',
  'common.copy': 'Copy',
  'common.retry': 'Retry',

  // Layout
  'layout.expandSidebar': 'Expand sidebar',
  'layout.collapseSidebar': 'Collapse sidebar',
  'layout.expandNavAria': 'Expand navigation',
  'layout.collapseNavAria': 'Collapse navigation',
  'layout.switchLangTitle': '切换为中文',
  'layout.lightModeTitle': 'Light mode',
  'layout.darkModeTitle': 'Dark mode',

  // Auth Extended
  'auth.usernamePlaceholder': 'Enter username',
  'auth.passwordPlaceholderSetup': 'At least 6 characters',
  'auth.passwordPlaceholderLogin': 'Enter password',
  'auth.errUsernameRequired': 'Please enter your username',
  'auth.errPasswordMin': 'Password must be at least 6 characters',
  'auth.errFailed': 'Authentication failed',
  'auth.errTitle': 'Sign-in failed',
  'auth.ssoNotAllowed': 'This SSO account is not registered here. Ask an administrator to add your user first.',
  'auth.userDisabled': 'This account has been disabled by an administrator.',
  'auth.ssoFailed': 'SSO sign-in failed. Please retry or check the identity provider configuration.',
  'auth.footerBrand': 'RedTeaBill',

  // Image Attachment Errors
  'image.readDataFailed': 'Failed to read image data',
  'image.readFileFailed': 'Failed to read image file',
  'image.invalidDataUrl': 'Invalid image data URL',
  'image.decodeFailed': 'Failed to decode image',
  'image.unsupportedType': 'Unsupported image type {mime}. Allowed: PNG, JPEG, WebP, GIF.',
  'image.unknownType': 'unknown',
  'image.canvasUnavailable': 'Canvas 2D context unavailable',
  'image.emptyPayload': 'Empty image payload',

  // AI Ledger Q&A
  'common.aiAsk.triggerBtn': 'Ask AI',
  'common.aiAsk.title': 'Ledger Q&A',
  'common.aiAsk.subtitle': 'Ask where the budget went or which box is gathering dust',
  'common.aiAsk.placeholder': 'e.g. How much did I spend on domains this year?',
  'common.aiAsk.send': 'Ask',
  'common.aiAsk.thinking': 'Checking',
  'common.aiAsk.failedTitle': 'Query Failed',
  'common.aiAsk.failed': 'Query failed',
  'common.aiAsk.emptyTitle': 'Ask about your ledger',
  'common.aiAsk.emptyDesc': 'Query yearly spend, upcoming renewals, idle VPS nodes, or power tiers.',
  'common.aiAsk.historyTitle': 'Recent Questions',
  'common.aiAsk.clear': 'Clear',
  'common.aiAsk.starter1': 'How much did I spend on domains this year?',
  'common.aiAsk.starter2': 'What renews in the next 30 days?',
  'common.aiAsk.starter3': 'Who are my top 5 vendors by spend?',
  'common.aiAsk.starter4': 'Which VPS nodes are mostly gathering dust?',
}

export const enCommonLists: Record<keyof typeof zhCommonLists, readonly string[]> = {
  'layout.sipQuotes': [
    '(Hands you an iced RedTea) Take a sip, bills can wait a second',
    'Sleepy RedTea vibes, until the cloud invoice wakes you right up',
    '114514? Relax, this month’s bill is nowhere near that number',
    'Free refills on tea—not on forgotten on-demand instances',
    'Steady on! Have a cold RedTea before checking the total',
    'Simple ops joy: flat cloud spend and iced tea in the fridge',
    'Psst: clicking the cup won’t magically apply a promo code',
    'Grab a sip and maybe spot a dusty subscription to cancel',
  ],
  'layout.deepSipQuotes': [
    '24yo sysadmin carefully auditing this month’s cloud bills...',
    'Achievement unlocked: Cup Clicker (Budget +0, Mood +114)',
    'Good times are here! (Remembered to stop the test VM)',
    'The cup is getting warm—time to trim an idle subscription?',
    'Easy there! Keep clicking and tea will spill into Prometheus',
    'Deep tea mode active: ignoring the renewal calendar for 5s',
  ],
  'auth.loginSubtitles': [
    'Thirsty? See how many black teas this month cost',
    'Check the cloud bill before the tea goes cold',
    'Another day counting spend in bottles of RedTea',
    'See how many cases of iced tea are left in the budget',
    'Take a sip first, then open this month’s invoice',
    'Bottoms up before facing the renewal calendar',
  ],
  'auth.footerQuotes': [
    'Steady on · Encrypted local storage',
    'Tea ready · Local AES-256-GCM vault',
    'Clear budgets · Calm renewal reminders',
    'Sip easy · Zero external telemetry',
  ],
}
