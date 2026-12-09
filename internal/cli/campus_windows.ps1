param([Parameter(Mandatory=$true)][ValidateSet('messages','schedule','catalog')][string]$Action)
$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName UIAutomationClient
Add-Type -AssemblyName UIAutomationTypes
$processes = Get-Process -ErrorAction SilentlyContinue | Where-Object { $_.ProcessName -match 'UniWeCom|comseucampus|数智东南' }
if (-not $processes) { @{state='client_not_running';error='数智东南客户端未运行'} | ConvertTo-Json -Compress; exit 1 }
$root = [System.Windows.Automation.AutomationElement]::RootElement
$window = $null
foreach ($p in $processes) {
  $cond = New-Object System.Windows.Automation.PropertyCondition([System.Windows.Automation.AutomationElement]::ProcessIdProperty, $p.Id)
  $candidate = $root.FindFirst([System.Windows.Automation.TreeScope]::Children, $cond)
  if ($candidate) { $window = $candidate; break }
}
if (-not $window) {
  try {
    $windows = $root.FindAll([System.Windows.Automation.TreeScope]::Children, [System.Windows.Automation.Condition]::TrueCondition)
    $window = $windows | Where-Object { $_.Current.Name -match '数智东南|UniWeCom' } | Select-Object -First 1
  } catch {}
}
if (-not $window) { @{state='client_not_running';error='未找到数智东南主窗口'} | ConvertTo-Json -Compress; exit 1 }
# Fetch the tree and properties together. CachedChildren preserves row ancestry.
$request = [System.Windows.Automation.CacheRequest]::new()
$request.TreeScope = [System.Windows.Automation.TreeScope]::Subtree
$request.TreeFilter = [System.Windows.Automation.Condition]::TrueCondition
$request.Add([System.Windows.Automation.AutomationElement]::NameProperty)
$request.Add([System.Windows.Automation.AutomationElement]::ControlTypeProperty)
$selection = [System.Windows.Automation.SelectionItemPattern]::IsSelectedProperty
$request.Add($selection)
try { $cached = $window.GetUpdatedCache($request) }
catch { @{state='accessibility_denied';error='无法读取客户端辅助功能树，请检查 Windows UI 自动化权限'} | ConvertTo-Json -Compress; exit 1 }

$target = if ($Action -eq 'messages') {'消息'} elseif ($Action -eq 'schedule') {'日程'} else {'工作台'}
$known = @('日常必备','出入校园','充值缴费','学业生活','教学科研','信息资源','党团组织','后勤医疗','迎新招生','我的奖勤助贷','其他')
$view = @{selected=$false; messageCenter=$false; month=$null; hasItem=$false}
$apps = [System.Collections.Generic.List[object]]::new()
$rows = [System.Collections.Generic.List[object]]::new()
$categories = [System.Collections.Generic.List[string]]::new()
$notices = [System.Collections.Generic.List[string]]::new()
$activeRows = [System.Collections.Generic.List[object]]::new()

function Read-CachedNode($node) {
  $name = $node.Cached.Name
  $isItem = $node.Cached.ControlType -eq [System.Windows.Automation.ControlType]::ListItem
  if ($isItem) {
    $view.hasItem = $true
    if ($Action -eq 'catalog') {
      if ($name) { $apps.Add(@{name=$name}) }
    } else {
      $parts = [System.Collections.Generic.List[string]]::new()
      $rows.Add($parts)
      $activeRows.Add($parts)
    }
  }
  if ($name) {
    if ($name -eq $target -and $node.GetCachedPropertyValue($selection) -eq $true) { $view.selected = $true }
    if ($name -eq '消息中心') { $view.messageCenter = $true }
    if (!$view.month -and $name -match '\d{4}年\d{1,2}月') { $view.month = $name }
    if ($Action -eq 'catalog' -and $known -contains $name -and !$categories.Contains($name)) { $categories.Add($name) }
    if ($Action -eq 'messages' -and $name -match '通知|提醒') { $notices.Add($name) }
    foreach ($parts in $activeRows) {
      if ($parts.Count -lt 4 -and !$parts.Contains($name)) { $parts.Add($name) }
    }
  }
  foreach ($child in $node.CachedChildren) { Read-CachedNode $child }
  if ($isItem -and $Action -ne 'catalog') { $activeRows.RemoveAt($activeRows.Count - 1) }
}
foreach ($node in $cached.CachedChildren) { Read-CachedNode $node }
$hasContent = if ($Action -eq 'messages') { $view.messageCenter -or $view.hasItem } else { [bool]$view.month }
if (!($view.selected -or $hasContent)) {
  $state = if ($Action -eq 'messages') {'switch_to_messages_tab'} elseif ($Action -eq 'schedule') {'switch_to_schedule_tab'} else {'switch_to_workbench_tab'}
  @{state=$state;error="请先在数智东南中打开「$target」视图"} | ConvertTo-Json -Compress
  exit 1
}
if ($Action -eq 'catalog') {
  $report = @{state='ok';app='数智东南';apps=$apps;categories=$categories}
} else {
  $items = [System.Collections.Generic.List[object]]::new()
  $centerNotices = [System.Collections.Generic.List[string]]::new()
  foreach ($parts in $rows) {
    if (!$parts.Count) { continue }
    if ($Action -eq 'messages') {
      $items.Add(@{title=$parts[0];preview=[string]$parts[1];time=[string]$parts[2]})
      if ($parts[0] -eq '消息中心') { $centerNotices.Add([string]$parts[1]) }
    } else {
      $items.Add(@{title=$parts[0];date=[string]$parts[1];time=[string]$parts[2];location=[string]$parts[3]})
    }
  }
  if ($Action -eq 'messages') {
    $centerNotices.AddRange($notices)
    $report = @{state='ok';view='消息';conversations=$items;notices=$centerNotices}
  } else {
    $report = @{state='ok';view='日程';month=$view.month;events=$items}
  }
}
$report | ConvertTo-Json -Depth 8 -Compress
