#![allow(clippy::result_large_err, clippy::large_enum_variant)]

pub mod leaf {
    pub mod host {
        pub mod v1 {
            tonic::include_proto!("leaf.host.v1");
        }
    }
}

pub use leaf::host::v1 as pb;
