param($serverIP, $serverName, $user)
$ErrorActionPreference = 'Stop'
$password = [Console]::ReadLine()
Add-Content "$env:windir\System32\drivers\etc\hosts" "$serverIP $serverName" -Encoding ascii
$rpc = [Net.Sockets.TcpClient]::new()
if (!$rpc.ConnectAsync($serverIP, 135).Wait(10000)) { throw "RPC endpoint unreachable" }
$rpc.Close()
Write-Host 'RPC endpoint mapper reachable'
$proc = Start-Process msiexec.exe -ArgumentList '/i C:\dcom\core.msi /qn /norestart /l*v C:\core.log' -Wait -PassThru
if ($proc.ExitCode -ne 0) {
    Get-Content C:\core.log -Tail 30
    throw "Client OPC Core installation failed $($proc.ExitCode)"
}
$env:OPCDA_TEST_REMOTE_HOST = $serverIP
$failed = $false
foreach ($arch in 'amd64','386') {
    foreach ($auth in 'none','default') {
        Write-Host "Testing $arch DCOM with $auth authentication"
        $env:OPCDA_TEST_AUTH = $auth
        $env:OPCDA_TEST_LOG = "C:\Windows\Temp\$arch-$auth.log"
        $password | C:\dcom\opcda-netonly.exe $user $serverName "C:\dcom\opcda-$arch.exe"
        $code = $LASTEXITCODE
        Get-Content $env:OPCDA_TEST_LOG
        if ($code -ne 0 -or !(Select-String -Path $env:OPCDA_TEST_LOG -SimpleMatch '--- PASS: TestRemoteDCOM')) {
            Write-Host "DCOM test failed for $arch with $auth authentication (exit $code)"
            $failed = $true
        }
    }
}
if ($failed) { throw 'Remote DCOM checks failed' }
