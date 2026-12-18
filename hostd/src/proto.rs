#![allow(clippy::result_large_err, clippy::large_enum_variant)]

pub mod wuwei {
    pub mod host {
        pub mod v1 {
            tonic::include_proto!("wuwei.host.v1");
        }
    }
}

pub use wuwei::host::v1 as pb;
