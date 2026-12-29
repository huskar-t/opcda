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
$secure = ConvertTo-SecureString $password -AsPlainText -Force
New-LocalUser -Name $user -Password $secure | Out-Null
$credential = [pscredential]::new("$env:COMPUTERNAME\$user", $secure)
$env:OPCDA_TEST_REMOTE_HOST = $serverIP
foreach ($arch in 'amd64','386') {
    $proc = Start-Process "C:\dcom\opcda-$arch.exe" -ArgumentList '-test.v -test.run ^TestRemoteDCOM$ -test.timeout 90s' -Credential $credential -WorkingDirectory 'C:\' -RedirectStandardOutput C:\out.txt -RedirectStandardError C:\err.txt -Wait -PassThru
    Get-Content C:\out.txt,C:\err.txt
    if ($proc.ExitCode -ne 0 -or !(Select-String -Path C:\out.txt -SimpleMatch '--- PASS: TestRemoteDCOM')) {
        throw "DCOM test failed for $arch (exit $($proc.ExitCode))"
    }
}
