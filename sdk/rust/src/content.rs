use crate::{parse, Client, Error, Result};
use base64::{engine::general_purpose::STANDARD, Engine};
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};
use sha2::{Digest, Sha256};
use std::io::{Read, Seek, SeekFrom, Write};

#[derive(Deserialize)]
pub struct Content {
    #[serde(rename = "ref")]
    pub reference: String,
    pub resume_id: String,
    pub version: String,
    pub chunk_size: usize,
    pub size: u64,
    pub name: String,
    pub mime_type: String,
    pub expires_at: String,
}

fn tag(value: &str) -> bool {
    value.len() == 64
        && value
            .bytes()
            .all(|b| b.is_ascii_digit() || (b'a'..=b'f').contains(&b))
}

impl Content {
    fn checked(self) -> Result<Self> {
        if !tag(&self.reference)
            || !tag(&self.resume_id)
            || self.size > 1 << 30
            || self.chunk_size != 262144
            || self.version.is_empty()
        {
            return Err(Error::malformed());
        }
        Ok(self)
    }
}

#[derive(Clone, Serialize, Deserialize)]
pub struct Checkpoint {
    pub resume_id: String,
    pub offset: u64,
    pub prefix_sha256: String,
}
fn output_error(_: std::io::Error) -> Error {
    Error::new("OUTPUT_UNAVAILABLE", "Cannot read or write partial output")
}

impl Client {
    pub fn request_content(&mut self, capability: &str, input: Value) -> Result<Content> {
        parse::<Content>(self.session.request(
            "content.request",
            json!({"capability":capability,"input":input}),
        )?)?
        .checked()
    }
    pub fn describe_content(&mut self, reference: &str) -> Result<Content> {
        let d = parse::<Content>(
            self.session
                .request("content.describe", json!({"ref":reference}))?,
        )?
        .checked()?;
        if reference != d.reference {
            return Err(Error::malformed());
        }
        Ok(d)
    }
    pub fn read_content_chunk(
        &mut self,
        d: &Content,
        offset: u64,
        length: usize,
    ) -> Result<Vec<u8>> {
        if offset > d.size || length == 0 || length > d.chunk_size {
            return Err(Error::new("INVALID_ARGUMENT", "Invalid content range"));
        }
        let r = self.session.request(
            "content.read",
            json!({"ref":d.reference,"version":d.version,"offset":offset,"length":length}),
        )?;
        let data = STANDARD
            .decode(r["data"].as_str().ok_or_else(Error::malformed)?)
            .map_err(|_| Error::malformed())?;
        if data.len() != length.min((d.size - offset) as usize) {
            return Err(Error::malformed());
        }
        Ok(data)
    }

    /// Use None and an empty private file at first. Return false from progress to
    /// pause. Persist a checkpoint only alongside its corresponding durable bytes.
    pub fn download<W: Read + Write + Seek>(
        &mut self,
        reference: &str,
        dst: &mut W,
        state: &mut Option<Checkpoint>,
        mut progress: impl FnMut(&Checkpoint, u64) -> bool,
    ) -> Result<Content> {
        let d = self.describe_content(reference)?;
        if state.as_ref().is_some_and(|s| s.resume_id != d.resume_id) {
            return Err(Error::new("CONTENT_CHANGED", "Start a fresh download"));
        }
        let mut offset = state.as_ref().map_or(0, |s| s.offset);
        let bad = || {
            Error::new(
                "OUTPUT_UNAVAILABLE",
                "Partial output differs from checkpoint",
            )
        };
        if offset > d.size
            || dst.seek(SeekFrom::End(0)).map_err(output_error)? != offset
            || dst.seek(SeekFrom::Start(0)).map_err(output_error)? != 0
        {
            return Err(bad());
        }
        let mut remaining = offset as usize;
        let mut buf = [0u8; 32768];
        let mut hash = Sha256::new();
        while remaining > 0 {
            let n = remaining.min(buf.len());
            dst.read_exact(&mut buf[..n]).map_err(output_error)?;
            hash.update(&buf[..n]);
            remaining -= n;
        }
        buf.fill(0);
        let digest = || format!("{:x}", hash.clone().finalize());
        if state.as_ref().is_some_and(|s| s.prefix_sha256 != digest()) {
            return Err(bad());
        }
        loop {
            let checkpoint = state.insert(Checkpoint {
                resume_id: d.resume_id.clone(),
                offset,
                prefix_sha256: format!("{:x}", hash.clone().finalize()),
            });
            if !progress(checkpoint, d.size) {
                return Err(Error::new("CANCELED", "Download paused"));
            }
            if offset == d.size && d.size != 0 {
                return Ok(d);
            }
            let data = self.read_content_chunk(
                &d,
                offset,
                ((d.size - offset) as usize).clamp(1, d.chunk_size),
            )?;
            if d.size == 0 {
                return Ok(d);
            }
            dst.write_all(&data).map_err(output_error)?;
            hash.update(&data);
            offset += data.len() as u64;
        }
    }
}
