use crate::{Error, Result};
use serde::Deserialize;
use serde_json::{json, Value};
use std::{
    io::{BufRead, BufReader, Read, Write},
    path::Path,
    process::{Child, Command, Stdio},
    sync::mpsc::{self, Receiver, RecvTimeoutError, Sender},
    time::Duration,
};

const MAX_REQUEST: usize = 256 << 10;
const MAX_RESPONSE: usize = (1 << 20) + 8192;

#[derive(Deserialize)]
struct Response {
    v: u8,
    id: u64,
    result: Option<Value>,
    error: Option<Error>,
}

pub(crate) struct Session {
    process: Option<Child>,
    requests: Option<Sender<Vec<u8>>>,
    replies: Receiver<Vec<u8>>,
    id: u64,
    timeout: Duration,
}

#[cfg(windows)]
fn connect(endpoint: &str) -> std::io::Result<std::fs::File> {
    use std::os::windows::fs::OpenOptionsExt;
    if !endpoint
        .strip_prefix(r"\\.\pipe\sjtu-bridge-sdk-")
        .is_some_and(|v| v.len() == 64 && v.bytes().all(|c| c.is_ascii_hexdigit()))
    {
        return Err(std::io::ErrorKind::InvalidInput.into());
    }
    std::fs::OpenOptions::new()
        .read(true)
        .write(true)
        .security_qos_flags(0x10000) // SECURITY_IDENTIFICATION
        .open(endpoint)
}

#[cfg(unix)]
fn connect(endpoint: &str) -> std::io::Result<std::os::unix::net::UnixStream> {
    let path = Path::new(endpoint);
    if !path.is_absolute()
        || !path
            .file_name()
            .and_then(|v| v.to_str())
            .and_then(|v| v.strip_prefix("s-"))
            .is_some_and(|v| v.len() == 16 && v.bytes().all(|c| c.is_ascii_hexdigit()))
    {
        return Err(std::io::ErrorKind::InvalidInput.into());
    }
    std::os::unix::net::UnixStream::connect(path)
}

type Reader = BufReader<Box<dyn Read + Send>>;
type Writer = Box<dyn Write + Send>;

fn attach(
    mut reader: Reader,
    mut writer: Writer,
    tx: &Sender<Vec<u8>>,
) -> Option<(Reader, Writer)> {
    let mut proof = [0u8; 64];
    getrandom::fill(&mut proof).ok()?;
    writer.write_all(&proof).ok()?;
    drop(writer);
    let mut line = Vec::new();
    reader
        .by_ref()
        .take(4097)
        .read_until(b'\n', &mut line)
        .ok()?;
    if line.len() > 4096 || line.last() != Some(&b'\n') {
        return None;
    }
    let frame: Response = serde_json::from_slice(&line).ok()?;
    if frame.v != 1 || frame.id != 0 {
        return None;
    }
    if frame.error.is_some() {
        let _ = tx.send(line);
        return None;
    }
    let reply = frame.result?;
    let mut pipe = connect(reply.get("endpoint")?.as_str()?).ok()?;
    let mut challenge = [0u8; 32];
    pipe.read_exact(&mut challenge).ok()?;
    if challenge
        .iter()
        .zip(&proof[..32])
        .fold(0u8, |diff, (a, b)| diff | (a ^ b))
        != 0
    {
        return None;
    }
    pipe.write_all(&proof[32..]).ok()?;
    proof.fill(0);
    Some((
        BufReader::new(Box::new(pipe.try_clone().ok()?)),
        Box::new(pipe),
    ))
}

impl Session {
    pub(crate) fn start(exe: &Path, connection: Option<&Path>, timeout: Duration) -> Result<Self> {
        if !exe.is_absolute()
            || connection.is_some_and(|p| !p.is_absolute())
            || timeout.is_zero()
            || timeout > Duration::from_secs(120)
        {
            return Err(Error::new(
                "INVALID_ARGUMENT",
                "Use trusted absolute paths and a timeout up to 120 seconds",
            ));
        }
        let mut command = Command::new(exe);
        #[cfg(windows)]
        {
            use std::os::windows::process::CommandExt;
            if !exe
                .extension()
                .is_some_and(|ext| ext.eq_ignore_ascii_case("exe"))
            {
                return Err(Error::new(
                    "INVALID_ARGUMENT",
                    "Expected a trusted .exe file",
                ));
            }
            command.creation_flags(0x08000000); // CREATE_NO_WINDOW
        }
        command.arg("sdk");
        let mode = match connection {
            Some(path) => {
                command.arg("attach").arg("--connection").arg(path);
                "connected"
            }
            None => {
                command.arg("serve").arg("--public");
                "public"
            }
        };
        let mut process = command
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .stderr(Stdio::null())
            .spawn()
            .map_err(|_| Error::new("BROKER_UNAVAILABLE", "Cannot start Bridge"))?;
        let writer: Writer = Box::new(process.stdin.take().expect("piped stdin"));
        let reader: Reader = BufReader::new(Box::new(process.stdout.take().expect("piped stdout")));
        let connected = connection.is_some();
        let (requests, rx) = mpsc::channel::<Vec<u8>>();
        let (tx, replies) = mpsc::channel();
        // A blocking reader works on Windows anonymous pipes as well as Unix.
        // There is at most one response outstanding, including the greeting.
        let mut session = Self {
            process: Some(process),
            requests: Some(requests),
            replies,
            id: 0,
            timeout,
        };
        std::thread::Builder::new()
            .name("sjtu-bridge".into())
            .spawn(move || {
                let (mut reader, mut writer) = if connected {
                    let Some(pair) = attach(reader, writer, &tx) else {
                        return;
                    };
                    pair
                } else {
                    (reader, writer)
                };
                loop {
                    let mut line = Vec::new();
                    if reader
                        .by_ref()
                        .take((MAX_RESPONSE + 2) as u64)
                        .read_until(b'\n', &mut line)
                        .is_err()
                        || line.len() > MAX_RESPONSE + 1
                        || line.last() != Some(&b'\n')
                        || tx.send(line).is_err()
                    {
                        break;
                    }
                    let Ok(data) = rx.recv() else { break };
                    if writer
                        .write_all(&data)
                        .and_then(|()| writer.flush())
                        .is_err()
                    {
                        break;
                    }
                }
            })
            .map_err(|_| Error::new("BROKER_UNAVAILABLE", "Cannot start pipe reader"))?;
        if session.receive()? != json!({"mode":mode}) {
            return Err(Error::malformed());
        }
        if connected {
            // The one-shot helper has delivered the address. It is no
            // longer part of the data path, even if it has not exited yet.
            session.stop_helper();
        }
        Ok(session)
    }

    fn receive(&mut self) -> Result<Value> {
        let raw = match self.replies.recv_timeout(self.timeout) {
            Ok(raw) => raw,
            Err(e) => {
                self.close();
                return Err(match e {
                    RecvTimeoutError::Timeout => Error::new("TIMEOUT", "SDK session timed out"),
                    RecvTimeoutError::Disconnected => {
                        Error::new("BROKER_UNAVAILABLE", "Bridge session stopped")
                    }
                });
            }
        };
        if let Ok(frame) = serde_json::from_slice::<Response>(&raw) {
            if frame.v == 1 && frame.id == self.id {
                match (frame.result, frame.error) {
                    (Some(v), None) => return Ok(v),
                    (None, Some(e)) => return Err(e),
                    _ => {}
                }
            }
        }
        self.close();
        Err(Error::malformed())
    }

    pub(crate) fn request(&mut self, method: &str, params: Value) -> Result<Value> {
        let tx = self
            .requests
            .as_ref()
            .ok_or_else(|| Error::new("SESSION_CLOSED", "Open a new Bridge session"))?;
        if !params.is_object() {
            return Err(Error::new("INVALID_ARGUMENT", "Expected an object"));
        }
        let mut data =
            serde_json::to_vec(&json!({"v":1,"id":self.id+1,"method":method,"params":params}))
                .map_err(|_| Error::new("INVALID_ARGUMENT", "Expected a JSON request"))?;
        if data.len() > MAX_REQUEST {
            return Err(Error::new(
                "INVALID_ARGUMENT",
                "SDK request exceeds 256 KiB",
            ));
        }
        data.push(b'\n');
        if tx.send(data).is_err() {
            self.close();
            return Err(Error::new("BROKER_UNAVAILABLE", "Bridge session stopped"));
        }
        self.id += 1;
        self.receive()
    }

    pub(crate) fn close(&mut self) {
        self.requests.take();
        self.stop_helper();
    }

    fn stop_helper(&mut self) {
        if let Some(mut process) = self.process.take() {
            if !matches!(process.try_wait(), Ok(Some(_))) {
                let _ = process.kill();
                let _ = process.wait();
            }
        }
    }
}

impl Drop for Session {
    fn drop(&mut self) {
        self.close()
    }
}
